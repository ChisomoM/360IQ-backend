package routes

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"backend/db"
	"backend/external/clients"
	"backend/internal/testdb"
	"backend/models"
	"backend/modules/captures"
	"backend/modules/profiles"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

const capTenant = "tenant-cap"

type capEnv struct {
	db    *gorm.DB
	e     *echo.Echo
	users map[string]models.User
	store *captures.MemoryStore
	ai    *captures.FakeAI
}

// newCapEnv wires the real capture routes and RequirePermission middleware to a
// test database. Users: admin (all, sees sensitive), user (ordinary), other (a
// second ordinary user), creator (capture.create only), guest (nothing).
func newCapEnv(t *testing.T) *capEnv {
	t.Helper()
	tdb := testdb.New(t)
	if err := profiles.Migrate(tdb, nil); err != nil {
		t.Fatal(err)
	}
	if err := captures.Migrate(tdb); err != nil {
		t.Fatal(err)
	}
	users := map[string]models.User{}
	for _, slug := range []string{"admin", "user", "creator", "guest"} {
		users[slug] = testdb.User(t, tdb, capTenant, slug)
	}
	other := testdb.User(t, tdb, capTenant, "user")
	other.Email = "second-user@example.com"
	tdb.Save(&other)
	users["other"] = other
	if err := db.EnsureProfilePermissions(tdb, capTenant); err != nil {
		t.Fatal(err)
	}
	if err := db.EnsureCapturePermissions(tdb, capTenant); err != nil {
		t.Fatal(err)
	}
	// creator: may capture and nothing else; guest: nothing
	if err := tdb.Exec("DELETE FROM role_permissions WHERE role_id IN (SELECT id FROM roles WHERE slug IN ('guest','creator'))").Error; err != nil {
		t.Fatal(err)
	}
	if err := tdb.Exec(`INSERT INTO role_permissions (role_id, permission_id, tenant_id)
		SELECT r.id, p.id, r.tenant_id FROM roles r JOIN permissions p ON p.tenant_id = r.tenant_id AND p.code = 'capture.create' WHERE r.slug = 'creator'`).Error; err != nil {
		t.Fatal(err)
	}

	ai := &captures.FakeAI{}
	ai.Media = func(req clients.MediaRequest) (string, error) {
		if strings.HasPrefix(req.MIME, "image/") {
			return `{"fields":[{"key":"person_first_name","value":"Bwalya","confidence":0.97,"region":"top line"},
			 {"key":"person_last_name","value":"Mwansa","confidence":0.96,"region":"top line"},
			 {"key":"person_email","value":"bwalya@mukuba.example.com","confidence":0.9,"region":"bottom"},
			 {"key":"company_name","value":"Mukuba Copper Ltd","confidence":0.5,"region":"logo"}]}`, nil
		}
		return `{"segments":[{"start_seconds":0,"text":"Met Chipo Banda."}]}`, nil
	}
	ai.Text = func(string) (string, error) {
		return `{"fields":[{"key":"person_first_name","value":"Chipo","confidence":0.9,"at_seconds":0},{"key":"person_last_name","value":"Banda","confidence":0.9,"at_seconds":0}]}`, nil
	}
	store := captures.NewMemoryStore()
	svc := captures.NewService(ai, ai, store)

	e := echo.New()
	api := e.Group("/api/v1", func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			u, ok := users[c.Request().Header.Get("X-Test-User")]
			if !ok {
				return echo.NewHTTPError(401, "Authentication required")
			}
			c.Set("user_id", u.ID.String())
			c.Set("tenant_id", capTenant)
			c.Set("tenantID", capTenant)
			c.Set("db", tdb.Where("tenant_id = ?", capTenant).Session(&gorm.Session{NewDB: false}))
			return next(c)
		}
	})
	r := &Router{}
	r.setupCaptureRoutes(api, captures.NewHandler(svc))
	return &capEnv{db: tdb, e: e, users: users, store: store, ai: ai}
}

func (c *capEnv) do(method, path, user, body string) (int, string) {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if user != "" {
		req.Header.Set("X-Test-User", user)
	}
	rec := httptest.NewRecorder()
	c.e.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

func (c *capEnv) upload(path, user, filename, contentType string, data []byte, fields map[string]string) (int, string) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for k, v := range fields {
		w.WriteField(k, v)
	}
	h := make(map[string][]string)
	h["Content-Disposition"] = []string{`form-data; name="file"; filename="` + filename + `"`}
	h["Content-Type"] = []string{contentType}
	part, _ := w.CreatePart(h)
	part.Write(data)
	w.Close()
	req := httptest.NewRequest("POST", path, &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	if user != "" {
		req.Header.Set("X-Test-User", user)
	}
	rec := httptest.NewRecorder()
	c.e.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

var httpJPEG = append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, []byte("jpeg body")...)

func TestEveryCaptureEndpointEnforcesItsPermission(t *testing.T) {
	c := newCapEnv(t)
	fake := uuid.NewString()
	type call struct{ method, path, body string }
	// permission needed -> which test users are allowed
	allow := map[string]map[string]bool{
		"any":    {"admin": true, "user": true, "other": true, "creator": true},
		"create": {"admin": true, "user": true, "other": true, "creator": true},
		"review": {"admin": true, "user": true, "other": true}, // creator lacks capture.review
	}
	calls := []struct {
		call
		needs string
		okFor int // status for allowed users on a bogus id (we only check it is not 401/403)
	}{
		{call{"GET", "/api/v1/captures/meta", ""}, "any", 200},
		{call{"GET", "/api/v1/captures", ""}, "any", 200},
		{call{"GET", "/api/v1/captures/count", ""}, "any", 200},
		{call{"GET", "/api/v1/captures/" + fake, ""}, "any", 404},
		{call{"GET", "/api/v1/captures/" + fake + "/image", ""}, "any", 404},
		{call{"POST", "/api/v1/captures/" + fake + "/retry", `{}`}, "any", 404},
		{call{"POST", "/api/v1/captures/note", `{"text":"x","client_key":"` + strings.Repeat("k", 10) + `"}`}, "create", 200},
		{call{"PUT", "/api/v1/captures/" + fake, `{"fields":[]}`}, "review", 404},
		{call{"POST", "/api/v1/captures/" + fake + "/confirm", `{}`}, "review", 404},
		{call{"POST", "/api/v1/captures/" + fake + "/reject", `{}`}, "review", 404},
	}
	for _, tc := range calls {
		if code, _ := c.do(tc.method, tc.path, "", tc.body); code != http.StatusUnauthorized {
			t.Errorf("%s %s without a user: %d", tc.method, tc.path, code)
		}
		if code, _ := c.do(tc.method, tc.path, "guest", tc.body); code != http.StatusForbidden {
			t.Errorf("%s %s as guest: %d", tc.method, tc.path, code)
		}
		for user := range c.users {
			if user == "guest" {
				continue
			}
			code, body := c.do(tc.method, tc.path, user, tc.body)
			if allow[tc.needs][user] {
				if code == http.StatusForbidden || code == http.StatusUnauthorized || code >= 500 {
					t.Errorf("%s %s as %s should be allowed, got %d %s", tc.method, tc.path, user, code, body)
				}
			} else if code != http.StatusForbidden {
				t.Errorf("%s %s as %s should be forbidden, got %d", tc.method, tc.path, user, code)
			}
		}
	}
	// the lead form and confirm also need profiles.manage; signals need profiles.view
	if code, _ := c.do("POST", "/api/v1/captures/lead", "creator", `{"person":{"first_name":"A"}}`); code != http.StatusForbidden {
		t.Errorf("lead form without profiles.manage: %d", code)
	}
	if code, _ := c.do("GET", "/api/v1/captures/signals?contact_id="+fake, "creator", ""); code != http.StatusForbidden {
		t.Errorf("signals without profiles.view: %d", code)
	}
	if code, _ := c.do("GET", "/api/v1/captures/signals?contact_id="+fake, "user", ""); code != http.StatusOK {
		t.Errorf("signals with profiles.view: %d", code)
	}
	if code, _ := c.upload("/api/v1/captures/card", "guest", "c.jpg", "image/jpeg", httpJPEG, nil); code != http.StatusForbidden {
		t.Errorf("card upload as guest: %d", code)
	}
}

func TestCaptureFlowOverHTTP(t *testing.T) {
	c := newCapEnv(t)
	// 1. a user uploads a card; it lands in their inbox
	code, resp := c.upload("/api/v1/captures/card", "user", "card.jpg", "image/jpeg", httpJPEG, map[string]string{"client_key": "card-key-0001", "event_name": "Mulungushi Expo 2026", "tz_offset": "120"})
	if code != 200 {
		t.Fatalf("%d %s", code, resp)
	}
	m := jsonOf(t, resp)
	id := dig(m, "data", "id").(string)
	if dig(m, "data", "status") != "NEEDS_REVIEW" || dig(m, "data", "event_name") != "Mulungushi Expo 2026" {
		t.Fatalf("%v", m)
	}
	if code, resp = c.upload("/api/v1/captures/card", "user", "card.jpg", "image/jpeg", httpJPEG, map[string]string{"client_key": "card-key-0001", "event_name": "Mulungushi Expo 2026", "tz_offset": "120"}); code != 200 || dig(jsonOf(t, resp), "data", "id") != id {
		t.Errorf("a repeated upload with the same key returns the same capture: %d %s", code, resp)
	}
	_, resp = c.do("GET", "/api/v1/captures/count", "user", "")
	if dig(jsonOf(t, resp), "data", "open") != float64(1) {
		t.Errorf("count: %s", resp)
	}
	if _, resp = c.do("GET", "/api/v1/captures/count", "other", ""); dig(jsonOf(t, resp), "data", "open") != float64(0) {
		t.Errorf("another ordinary user does not see it: %s", resp)
	}

	// 2. the image is served only to authorised users
	img := func(user string) (int, string, string) {
		req := httptest.NewRequest("GET", "/api/v1/captures/"+id+"/image", nil)
		req.Header.Set("X-Test-User", user)
		rec := httptest.NewRecorder()
		c.e.ServeHTTP(rec, req)
		return rec.Code, rec.Header().Get("Content-Type"), rec.Header().Get("Cache-Control")
	}
	if code, ct, cc := img("user"); code != 200 || ct != "image/jpeg" || !strings.Contains(cc, "no-store") {
		t.Errorf("owner: %d %s %s", code, ct, cc)
	}
	if code, _, _ := img("admin"); code != 200 {
		t.Errorf("admin: %d", code)
	}
	if code, _, _ := img("other"); code != http.StatusForbidden {
		t.Errorf("another ordinary reviewer must not get the image: %d", code)
	}
	if code, _, _ := img("creator"); code != http.StatusNotFound {
		t.Errorf("a user who can neither review nor own it must not learn it exists: %d", code)
	}
	if code, _, _ := img("guest"); code != http.StatusForbidden {
		t.Errorf("guest: %d", code)
	}

	// 3. another ordinary reviewer sees masked values; the owner and admin see real ones
	field := func(body, key string) string {
		for _, f := range dig(jsonOf(t, body), "data", "fields").([]interface{}) {
			fm := f.(map[string]interface{})
			if fm["key"] == key {
				return fm["value"].(string)
			}
		}
		return ""
	}
	_, resp = c.do("GET", "/api/v1/captures/"+id, "other", "")
	if v := field(resp, "person_email"); strings.Contains(v, "bwalya") || v == "" {
		t.Errorf("email must be masked for another user: %q", v)
	}
	if dig(jsonOf(t, resp), "data", "masked") != true {
		t.Error("masked flag")
	}
	_, resp = c.do("GET", "/api/v1/captures/"+id, "user", "")
	if field(resp, "person_email") != "bwalya@mukuba.example.com" {
		t.Errorf("owner: %s", resp)
	}
	// ... and cannot act on a capture they may not read
	if code, _ := c.do("POST", "/api/v1/captures/"+id+"/confirm", "other", `{}`); code != http.StatusForbidden {
		t.Errorf("confirm by someone who sees only masked data: %d", code)
	}
	if code, _ := c.do("POST", "/api/v1/captures/"+id+"/reject", "other", `{}`); code != http.StatusForbidden {
		t.Errorf("reject: %d", code)
	}

	// 4. confirm, twice
	body := `{"fields":[{"id":"f1","action":"accept"},{"id":"f2","action":"accept"},{"id":"f3","action":"edit","value":"bwalya.m@mukuba.example.com"}]}`
	code, resp = c.do("POST", "/api/v1/captures/"+id+"/confirm", "user", body)
	if code != 200 {
		t.Fatalf("%d %s", code, resp)
	}
	personID := dig(jsonOf(t, resp), "data", "person_id").(string)
	if dig(jsonOf(t, resp), "data", "company_id") != nil {
		t.Error("the unconfirmed company name was not used to create a company")
	}
	code, resp = c.do("POST", "/api/v1/captures/"+id+"/confirm", "user", body)
	if code != 200 || dig(jsonOf(t, resp), "data", "already_confirmed") != true || dig(jsonOf(t, resp), "data", "person_id") != personID {
		t.Errorf("second confirm: %d %s", code, resp)
	}
	var email string
	c.db.Model(&models.Contact{}).Where("id = ?", personID).Pluck("email", &email)
	if email != "bwalya.m@mukuba.example.com" {
		t.Errorf("edited email: %q", email)
	}
	// 5. the capturing user, now past review, sees masked values, and signals are masked too
	_, resp = c.do("GET", "/api/v1/captures/"+id, "user", "")
	if strings.Contains(resp, "bwalya.m@") {
		t.Error("after review an ordinary user sees the masked email")
	}
	if code, _, _ := img("user"); code != http.StatusForbidden {
		t.Errorf("owner's image after review: %d", code)
	}
	_, resp = c.do("GET", "/api/v1/captures/signals?contact_id="+personID, "user", "")
	if strings.Contains(resp, "bwalya.m@") || !strings.Contains(resp, "person_email") {
		t.Errorf("signals for an ordinary user: %s", resp)
	}
	_, resp = c.do("GET", "/api/v1/captures/signals?contact_id="+personID, "admin", "")
	if !strings.Contains(resp, "bwalya.m@mukuba.example.com") {
		t.Errorf("signals for admin: %s", resp)
	}
}

func TestLeadFormAndDuplicateDecisionOverHTTP(t *testing.T) {
	c := newCapEnv(t)
	form := func(key, extra string) (int, map[string]interface{}) {
		code, resp := c.do("POST", "/api/v1/captures/lead", "user",
			`{"client_key":"`+key+`","event_name":"Mulungushi Expo 2026","person":{"first_name":"Dina","last_name":"Zulu","email":"dina@example.com"},"company":{"name":"Zulu Traders"},"need":"2 forklifts"`+extra+`}`)
		return code, jsonOf(t, resp)
	}
	code, m := form("lead-key-00001", "")
	if code != 200 || dig(m, "data", "person_outcome") != "CREATED" || dig(m, "data", "company_outcome") != "CREATED" {
		t.Fatalf("%d %v", code, m)
	}
	// the same company again: possible duplicate, nothing saved, the matches come back
	code, m = c.do2(t, "POST", "/api/v1/captures/lead", "user", `{"client_key":"lead-key-00002","person":{"first_name":"Eli","last_name":"Tembo"},"company":{"name":"Zulu Traders"}}`)
	if code != http.StatusConflict || dig(m, "data", "decision_required") != "company" {
		t.Fatalf("%d %v", code, m)
	}
	cands := dig(m, "data", "match", "candidates").([]interface{})
	if len(cands) != 1 {
		t.Fatalf("candidates: %v", cands)
	}
	companyID := cands[0].(map[string]interface{})["id"].(string)
	if n := countRows(t, c.db, "contacts", "first_name = 'Eli'"); n != 0 {
		t.Error("nothing saved without a choice")
	}
	code, m = c.do2(t, "POST", "/api/v1/captures/lead", "user", `{"client_key":"lead-key-00002","person":{"first_name":"Eli","last_name":"Tembo"},"company":{"name":"Zulu Traders"},"company_choice":{"action":"link","id":"`+companyID+`"}}`)
	if code != 200 || dig(m, "data", "company_outcome") != "LINKED" || dig(m, "data", "company_id") != companyID {
		t.Fatalf("%d %v", code, m)
	}
	if code, _ := c.do("POST", "/api/v1/captures/lead", "user", `{"person":{}}`); code != 400 {
		t.Errorf("an empty form: %d", code)
	}
	if code, _ := c.do("POST", "/api/v1/captures/lead", "user", `not json`); code != 400 {
		t.Errorf("bad body: %d", code)
	}
}

func (c *capEnv) do2(t *testing.T, method, path, user, body string) (int, map[string]interface{}) {
	t.Helper()
	code, resp := c.do(method, path, user, body)
	return code, jsonOf(t, resp)
}

func countRows(t *testing.T, g *gorm.DB, table, where string) int64 {
	t.Helper()
	var n int64
	if err := g.Table(table).Where(where).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

func TestCaptureUploadLimitsAndContentSniffingOverHTTP(t *testing.T) {
	c := newCapEnv(t)
	if code, _ := c.upload("/api/v1/captures/card", "user", "card.jpg", "image/jpeg", []byte("<html><script>1</script></html>"), nil); code != 400 {
		t.Errorf("html named .jpg: %d", code)
	}
	if code, _ := c.upload("/api/v1/captures/card", "user", "card.jpg", "image/jpeg", append(httpJPEG, make([]byte, captures.MaxImageBytes)...), nil); code != 400 {
		t.Errorf("an oversized image: %d", code)
	}
	if code, _ := c.upload("/api/v1/captures/voice", "user", "v.webm", "audio/webm", httpJPEG, nil); code != 400 {
		t.Errorf("an image sent as a recording: %d", code)
	}
	webm := append([]byte{0x1A, 0x45, 0xDF, 0xA3}, []byte("opus")...)
	code, resp := c.upload("/api/v1/captures/voice", "user", "v.webm", "audio/webm;codecs=opus", webm, nil)
	if code != 200 || dig(jsonOf(t, resp), "data", "status") != "NEEDS_REVIEW" {
		t.Errorf("a webm/opus debrief: %d %s", code, resp)
	}
	if c.store.Count() != 0 {
		t.Error("the recording is deleted once transcribed")
	}
	if code, _ := c.upload("/api/v1/captures/card", "user", "", "image/jpeg", nil, nil); code != 400 {
		t.Errorf("empty file: %d", code)
	}
	// a request with no file part
	code, resp = c.do("POST", "/api/v1/captures/card", "user", `{}`)
	if code != 400 {
		t.Errorf("no multipart body: %d %s", code, resp)
	}
}

func TestAIOutageStillPreservesCaptureOverHTTP(t *testing.T) {
	c := newCapEnv(t)
	c.ai.Text = func(string) (string, error) { return "", http.ErrHandlerTimeout }
	code, resp := c.do("POST", "/api/v1/captures/note", "user", `{"text":"Met Eli Tembo about forklifts","client_key":"note-key-00001"}`)
	m := jsonOf(t, resp)
	if code != 200 || dig(m, "data", "status") != "AI_FAILED" || dig(m, "data", "can_retry") != true || dig(m, "data", "text") != "Met Eli Tembo about forklifts" {
		t.Fatalf("%d %s", code, resp)
	}
	id := dig(m, "data", "id").(string)
	c.ai.Text = func(string) (string, error) {
		return `{"fields":[{"key":"person_first_name","value":"Eli","confidence":0.9},{"key":"need","value":"forklifts","confidence":0.9}]}`, nil
	}
	code, resp = c.do("POST", "/api/v1/captures/"+id+"/retry", "user", `{}`)
	if code != 200 || dig(jsonOf(t, resp), "data", "status") != "NEEDS_REVIEW" {
		t.Errorf("retry: %d %s", code, resp)
	}
	var out map[string]interface{}
	_ = json.Unmarshal([]byte(resp), &out)
}
