package routes

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"backend/internal/testdb"
	"backend/models"
	"backend/modules/profiles"
	"backend/modules/proposals"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

const propTenant = "tenant-proposals"

type propHook struct{ applied int }

func (h *propHook) Type() string       { return "test.http" }
func (h *propHook) Permission() string { return "test.review" }
func (h *propHook) Validate(c json.RawMessage) error {
	if strings.Contains(string(c), `"bad"`) {
		return errors.New("bad content")
	}
	return nil
}
func (h *propHook) Apply(*gorm.DB, profiles.Actor, *models.Proposal, json.RawMessage) error {
	h.applied++
	return nil
}

type propEnv struct {
	db    *gorm.DB
	e     *echo.Echo
	svc   *proposals.Service
	hook  *propHook
	users map[string]models.User
}

// newPropEnv wires the real proposal routes and RequirePermission to a test
// database. Users: reviewer (documents.read and test.review), reader
// (documents.read only), guest (nothing).
func newPropEnv(t *testing.T) *propEnv {
	t.Helper()
	tdb := testdb.New(t)
	if err := proposals.Migrate(tdb); err != nil {
		t.Fatal(err)
	}
	users := map[string]models.User{
		"reviewer": testdb.User(t, tdb, propTenant, "reviewer"),
		"reader":   testdb.User(t, tdb, propTenant, "reader"),
		"guest":    testdb.User(t, tdb, propTenant, "guest"),
	}
	grant := func(code string, roles ...string) {
		perm := models.Permission{TenantID: propTenant, Code: code, Description: "x"}
		if err := tdb.Create(&perm).Error; err != nil {
			t.Fatal(err)
		}
		for _, r := range roles {
			if err := tdb.Exec(`INSERT INTO role_permissions (role_id, permission_id, tenant_id)
				SELECT r.id, ?, r.tenant_id FROM roles r WHERE r.slug = ? AND r.tenant_id = ?`, perm.ID, r, propTenant).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	grant(proposals.PermInbox, "reviewer", "reader")
	grant("test.review", "reviewer")

	hook := &propHook{}
	svc := &proposals.Service{HasPermission: proposals.CheckPermission}
	svc.RegisterHook(hook)

	e := echo.New()
	api := e.Group("/api/v1", func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			u, ok := users[c.Request().Header.Get("X-Test-User")]
			if !ok {
				return echo.NewHTTPError(401, "Authentication required")
			}
			c.Set("user_id", u.ID.String())
			c.Set("tenant_id", propTenant)
			c.Set("tenantID", propTenant)
			c.Set("db", tdb.Where("tenant_id = ?", propTenant).Session(&gorm.Session{NewDB: false}))
			return next(c)
		}
	})
	r := &Router{}
	r.SetupProposalRoutes(api, proposals.NewHandler(svc))
	return &propEnv{db: tdb, e: e, svc: svc, hook: hook, users: users}
}

func (p *propEnv) do(method, path, user, body string) (int, string) {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if user != "" {
		req.Header.Set("X-Test-User", user)
	}
	rec := httptest.NewRecorder()
	p.e.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

func (p *propEnv) create(t *testing.T, fingerprint string) uuid.UUID {
	t.Helper()
	pr, err := p.svc.Create(context.Background(), p.db, propTenant, proposals.NewProposal{
		Type: "test.http", Feature: "test", Fingerprint: fingerprint, Summary: "A claim",
		Content: json.RawMessage(`{"role":"CFO"}`), Confidence: 0.5, ConfidenceReason: "One page says so",
		Evidence: []proposals.Evidence{{Kind: proposals.EvidenceWeb, URL: "https://example.com", Quote: "CFO"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return pr.ID
}

func TestProposalEndpointsOverHTTP(t *testing.T) {
	p := newPropEnv(t)
	id := p.create(t, "fp-1").String()
	denyID := p.create(t, "fp-2").String()

	// guest lacks documents.read; reader has it but not the type's permission
	for _, path := range []string{"/api/v1/proposals", "/api/v1/proposals/" + id} {
		if code, _ := p.do("GET", path, "", ""); code != http.StatusUnauthorized {
			t.Errorf("%s without user: %d", path, code)
		}
		if code, _ := p.do("GET", path, "guest", ""); code != http.StatusForbidden {
			t.Errorf("%s as guest: %d", path, code)
		}
	}
	code, body := p.do("GET", "/api/v1/proposals", "reader", "")
	if code != 200 || dig(jsonOf(t, body), "data", "total") != float64(0) {
		t.Errorf("reader list: %d %s", code, body)
	}
	if code, _ := p.do("GET", "/api/v1/proposals/"+id, "reader", ""); code != http.StatusNotFound {
		t.Errorf("reader get: %d", code)
	}
	if code, _ := p.do("POST", "/api/v1/proposals/"+id+"/approve", "reader", `{}`); code != http.StatusForbidden {
		t.Errorf("reader approve: %d", code)
	}

	code, body = p.do("GET", "/api/v1/proposals?status=PROPOSED", "reviewer", "")
	m := jsonOf(t, body)
	if code != 200 || dig(m, "data", "total") != float64(2) {
		t.Fatalf("reviewer list: %d %s", code, body)
	}
	item := dig(m, "data", "items").([]interface{})[0].(map[string]interface{})
	if item["band"] != proposals.BandMedium || item["content"].(map[string]interface{})["role"] != "CFO" || item["fingerprint"] != nil {
		t.Errorf("view shape: %v", item)
	}
	if code, _ := p.do("GET", "/api/v1/proposals?subject_id=nope", "reviewer", ""); code != 400 {
		t.Errorf("bad subject_id: %d", code)
	}

	if code, body := p.do("PUT", "/api/v1/proposals/"+id, "reviewer", `{"edited":{"bad":1}}`); code != 400 {
		t.Errorf("invalid edit: %d %s", code, body)
	}
	code, body = p.do("PUT", "/api/v1/proposals/"+id, "reviewer", `{"edited":{"role":"Finance Director"}}`)
	if code != 200 || dig(jsonOf(t, body), "data", "edited", "role") != "Finance Director" {
		t.Errorf("edit: %d %s", code, body)
	}
	code, body = p.do("POST", "/api/v1/proposals/"+id+"/approve", "reviewer", ``)
	if code != 200 || dig(jsonOf(t, body), "data", "status") != proposals.StatusApproved || p.hook.applied != 1 {
		t.Errorf("approve: %d %s", code, body)
	}
	if code, _ := p.do("POST", "/api/v1/proposals/"+id+"/approve", "reviewer", `{}`); code != http.StatusConflict {
		t.Errorf("approve twice: %d", code)
	}

	if code, _ := p.do("POST", "/api/v1/proposals/"+denyID+"/deny", "reviewer", `{"reason":""}`); code != 400 {
		t.Errorf("deny without reason: %d", code)
	}
	code, body = p.do("POST", "/api/v1/proposals/"+denyID+"/deny", "reviewer", `{"reason":"Not this person"}`)
	if code != 200 || dig(jsonOf(t, body), "data", "status") != proposals.StatusDenied {
		t.Errorf("deny: %d %s", code, body)
	}
	if code, _ := p.do("GET", "/api/v1/proposals/"+uuid.NewString(), "reviewer", ""); code != http.StatusNotFound {
		t.Errorf("unknown id: %d", code)
	}
	if code, _ := p.do("GET", "/api/v1/proposals/not-a-uuid", "reviewer", ""); code != http.StatusNotFound {
		t.Errorf("bad id: %d", code)
	}
}
