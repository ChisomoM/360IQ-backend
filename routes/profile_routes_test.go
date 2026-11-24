package routes

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"backend/db"
	"backend/internal/testdb"
	"backend/models"
	"backend/modules/accounts"
	"backend/modules/profiles"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

const routeTenant = "tenant-a"

// routeEnv wires the real routes and RequirePermission middleware to a test
// database, replacing only JWT and tenant middleware with a shim that sets the
// same context values.
type routeEnv struct {
	db    *gorm.DB
	e     *echo.Echo
	users map[string]models.User
}

func newRouteEnv(t *testing.T) *routeEnv {
	t.Helper()
	tdb := testdb.New(t)
	if err := profiles.Migrate(tdb, nil); err != nil {
		t.Fatal(err)
	}
	users := map[string]models.User{}
	for _, slug := range []string{"admin", "user", "guest"} {
		users[slug] = testdb.User(t, tdb, routeTenant, slug)
	}
	// "guest" is a system role that never receives the ProfileIQ permissions
	if err := db.EnsureProfilePermissions(tdb, routeTenant); err != nil {
		t.Fatal(err)
	}
	if err := tdb.Exec("DELETE FROM role_permissions WHERE role_id IN (SELECT id FROM roles WHERE slug = 'guest')").Error; err != nil {
		t.Fatal(err)
	}

	// documents.read is an existing permission that the documents tab also needs
	docRead := models.Permission{TenantID: routeTenant, Code: "documents.read", Description: "x"}
	if err := tdb.Create(&docRead).Error; err != nil {
		t.Fatal(err)
	}
	if err := tdb.Exec(`INSERT INTO role_permissions (role_id, permission_id, tenant_id)
		SELECT id, ?, tenant_id FROM roles WHERE slug IN ('admin', 'user')`, docRead.ID).Error; err != nil {
		t.Fatal(err)
	}

	e := echo.New()
	api := e.Group("/api/v1", func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			u, ok := users[c.Request().Header.Get("X-Test-User")]
			if !ok {
				return echo.NewHTTPError(401, "Authentication required")
			}
			c.Set("user_id", u.ID.String())
			c.Set("tenant_id", routeTenant)
			c.Set("tenantID", routeTenant)
			c.Set("db", tdb.Where("tenant_id = ?", routeTenant).Session(&gorm.Session{NewDB: false}))
			return next(c)
		}
	})
	r := &Router{}
	r.setupProfileRoutes(api, profiles.NewHandler())
	r.setupAccountRoutes(api, accounts.NewHandler(accounts.NewService(nil)))
	return &routeEnv{db: tdb, e: e, users: users}
}

func (r *routeEnv) do(method, path, user, body string) (int, string) {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if user != "" {
		req.Header.Set("X-Test-User", user)
	}
	rec := httptest.NewRecorder()
	r.e.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

func TestEveryProfileEndpointEnforcesItsPermission(t *testing.T) {
	r := newRouteEnv(t)
	admin := profiles.Actor{UserID: r.users["admin"].ID, TenantID: routeTenant, CanSeeSensitive: true, User: func() *models.User { u := r.users["admin"]; return &u }()}
	co, _ := profiles.CreateCompany(r.db, admin, profiles.CompanyInput{Name: "Alpha Ltd", Phone: "0977000999"}, profiles.CreateOptions{})
	p1, _ := profiles.CreatePerson(r.db, admin, profiles.PersonInput{FirstName: "Ann", LastName: "One", Email: "ann.one@example.com", CompanyID: &co.ID}, profiles.CreateOptions{})
	p2, _ := profiles.CreatePerson(r.db, admin, profiles.PersonInput{FirstName: "Bob", LastName: "Two", Email: "bob.two@example.com"}, profiles.CreateOptions{})
	id := func(u uuid.UUID) string { return u.String() }
	fake := uuid.NewString()

	type call struct{ method, path, body, needs string }
	calls := []call{
		{"GET", "/api/v1/profiles/meta", "", "view"},
		{"GET", "/api/v1/profiles/people", "", "view"},
		{"POST", "/api/v1/profiles/people/check-duplicates", `{"first_name":"A"}`, "view"},
		{"GET", "/api/v1/profiles/people/" + id(p1.ID), "", "view"},
		{"GET", "/api/v1/profiles/people/" + id(p1.ID) + "/timeline", "", "view"},
		{"GET", "/api/v1/profiles/companies", "", "view"},
		{"POST", "/api/v1/profiles/companies/check-duplicates", `{"name":"x"}`, "view"},
		{"GET", "/api/v1/profiles/companies/" + id(co.ID), "", "view"},
		{"GET", "/api/v1/profiles/companies/" + id(co.ID) + "/people", "", "view"},
		{"GET", "/api/v1/profiles/companies/" + id(co.ID) + "/timeline", "", "view"},
		{"GET", "/api/v1/profiles/companies/" + id(co.ID) + "/deals", "", "view"},
		{"GET", "/api/v1/profiles/companies/" + id(co.ID) + "/contracts", "", "view"},
		{"GET", "/api/v1/profiles/companies/" + id(co.ID) + "/documents", "", "view"},
		{"GET", "/api/v1/accounts", "", "view"},
		{"GET", "/api/v1/accounts/" + id(co.ID), "", "view"},
		{"GET", "/api/v1/accounts/" + id(co.ID) + "/contacts", "", "view"},
		{"POST", "/api/v1/profiles/people", `{"first_name":"Cy","last_name":"Three"}`, "manage"},
		{"PUT", "/api/v1/profiles/people/" + id(p1.ID), `{"title":"x"}`, "manage"},
		{"POST", "/api/v1/profiles/people/" + id(p1.ID) + "/timeline", `{"kind":"NOTE","summary":"x"}`, "manage"},
		{"POST", "/api/v1/profiles/people/" + id(p1.ID) + "/links", `{"company_id":"` + fake + `"}`, "manage"},
		{"POST", "/api/v1/profiles/people/" + id(p1.ID) + "/job-change", `{"new_company_id":"` + fake + `"}`, "manage"},
		{"PUT", "/api/v1/profiles/links/" + fake, `{"title":"x"}`, "manage"},
		{"POST", "/api/v1/profiles/fields/" + fake + "/confirm", ``, "manage"},
		{"POST", "/api/v1/profiles/companies", `{"name":"New Co Ltd"}`, "manage"},
		{"PUT", "/api/v1/profiles/companies/" + id(co.ID), `{"industry":"x"}`, "manage"},
		{"POST", "/api/v1/profiles/companies/" + id(co.ID) + "/timeline", `{"kind":"NOTE","summary":"x"}`, "manage"},
		{"POST", "/api/v1/profiles/companies/" + id(co.ID) + "/documents", `{"document_id":"` + fake + `"}`, "manage"},
		{"DELETE", "/api/v1/profiles/companies/" + id(co.ID) + "/documents/" + fake, ``, "manage"},
		{"POST", "/api/v1/accounts", `{"name":"Old Style Co","website":"https://old.example.com"}`, "manage"},
		{"PUT", "/api/v1/accounts/" + id(co.ID), `{"name":"Alpha Ltd","website":"https://alpha.example.com"}`, "manage"},
		{"POST", "/api/v1/accounts/" + id(co.ID) + "/contacts", `{"first_name":"A","email":"a@example.com"}`, "manage"},
		{"PUT", "/api/v1/contacts/" + id(p1.ID), `{"first_name":"A","email":"a@example.com"}`, "manage"},
		{"POST", "/api/v1/accounts/" + id(co.ID) + "/business-units", `{"name":"BU"}`, "manage"},
		{"PUT", "/api/v1/business-units/" + fake, `{"name":"BU"}`, "manage"},
		{"DELETE", "/api/v1/business-units/" + fake, ``, "manage"},
		{"GET", "/api/v1/profiles/merges", "", "merge"},
		{"POST", "/api/v1/profiles/merges", `{"entity_type":"PERSON","survivor_id":"` + id(p1.ID) + `","merged_id":"` + id(p2.ID) + `"}`, "merge"},
		{"GET", "/api/v1/profiles/merges/" + fake, "", "merge"},
		{"POST", "/api/v1/profiles/merges/" + fake + "/undo", ``, "merge"},
	}
	allowed := map[string]map[string]bool{
		"admin": {"view": true, "manage": true, "merge": true},
		"user":  {"view": true, "manage": true, "merge": false},
		"guest": {"view": false, "manage": false, "merge": false},
	}
	// run the merge call last so the other calls still see both people
	for _, who := range []string{"guest", "user", "admin"} {
		for _, c := range calls {
			code, body := r.do(c.method, c.path, who, c.body)
			if !allowed[who][c.needs] {
				if code != http.StatusForbidden {
					t.Errorf("%s %s %s: expected 403 for %s, got %d %s", who, c.method, c.path, c.needs, code, body)
				}
				continue
			}
			if code == http.StatusForbidden || code == http.StatusUnauthorized {
				t.Errorf("%s %s %s: must be allowed, got %d %s", who, c.method, c.path, code, body)
			}
		}
	}
	// without authentication nothing is served
	for _, c := range calls[:3] {
		if code, _ := r.do(c.method, c.path, "", c.body); code != http.StatusUnauthorized {
			t.Errorf("anonymous %s %s: expected 401, got %d", c.method, c.path, code)
		}
	}
}

func TestPermissionOverridesApplyToProfileEndpoints(t *testing.T) {
	r := newRouteEnv(t)
	u := r.users["user"]
	var perm models.Permission
	r.db.First(&perm, "tenant_id = ? AND code = ?", routeTenant, "profiles.manage")
	if err := r.db.Create(&models.UserPermissionOverride{TenantID: routeTenant, UserID: u.ID, PermissionID: perm.ID, Granted: false}).Error; err != nil {
		t.Fatal(err)
	}
	if code, _ := r.do("POST", "/api/v1/profiles/people", "user", `{"first_name":"A","last_name":"B"}`); code != http.StatusForbidden {
		t.Fatalf("a denied override must remove access, got %d", code)
	}
	if code, _ := r.do("GET", "/api/v1/profiles/people", "user", ""); code != http.StatusOK {
		t.Fatalf("view stays allowed, got %d", code)
	}
}

func TestHTTPResponsesAreMaskedForUsersWithoutViewSensitive(t *testing.T) {
	r := newRouteEnv(t)
	admin := r.users["admin"]
	a := profiles.Actor{UserID: admin.ID, TenantID: routeTenant, CanSeeSensitive: true, User: &admin}
	co, _ := profiles.CreateCompany(r.db, a, profiles.CompanyInput{Name: "Alpha Ltd", Email: "ops@alpha.example.com", Phone: "0977000999", Notes: "COMPANYSECRET"}, profiles.CreateOptions{})
	res, err := profiles.CreatePerson(r.db, a, profiles.PersonInput{FirstName: "Ann", LastName: "One", Email: "ann.private@example.com", Phone: "0977123456", Notes: "PERSONSECRET", CompanyID: &co.ID}, profiles.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	paths := []string{
		"/api/v1/profiles/people", "/api/v1/profiles/people/" + res.ID.String(), "/api/v1/profiles/people/" + res.ID.String() + "/timeline",
		"/api/v1/profiles/companies", "/api/v1/profiles/companies/" + co.ID.String(), "/api/v1/profiles/companies/" + co.ID.String() + "/people",
		"/api/v1/accounts", "/api/v1/accounts/" + co.ID.String(), "/api/v1/accounts/" + co.ID.String() + "/contacts",
	}
	for _, p := range paths {
		code, body := r.do("GET", p, "user", "")
		if code != http.StatusOK {
			t.Errorf("GET %s as user: %d %s", p, code, body)
			continue
		}
		for _, secret := range []string{"ann.private", "123456", "PERSONSECRET", "COMPANYSECRET", "ops@alpha", "000999"} {
			if strings.Contains(body, secret) {
				t.Errorf("GET %s leaks %q to a user without view_sensitive: %s", p, secret, body)
			}
		}
		if !strings.Contains(body, profilesMaskMarker) && !strings.Contains(p, "timeline") && !strings.HasSuffix(p, "/people") {
			t.Errorf("GET %s: expected masked values, got %s", p, body)
		}
	}
	code, body := r.do("GET", "/api/v1/profiles/people/"+res.ID.String(), "admin", "")
	if code != http.StatusOK || !strings.Contains(body, "ann.private@example.com") {
		t.Errorf("admin sees real values: %d %s", code, body)
	}
	// the meta endpoint tells the UI what the caller may do
	_, body = r.do("GET", "/api/v1/profiles/meta", "user", "")
	var meta struct {
		Data struct{ Permissions map[string]bool }
	}
	_ = json.Unmarshal([]byte(body), &meta)
	if !meta.Data.Permissions["view"] || !meta.Data.Permissions["manage"] || meta.Data.Permissions["merge"] || meta.Data.Permissions["view_sensitive"] {
		t.Errorf("meta permissions: %s", body)
	}
}

const profilesMaskMarker = "•"
