package routes

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"backend/internal/llm"
	"backend/internal/llm/llmtest"
	"backend/internal/testdb"
	"backend/models"
	"backend/modules/agents"
	"backend/modules/agents/tools"
	"backend/modules/captures"
	"backend/modules/profiles"
	"backend/modules/proposals"
	"backend/modules/research"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

type researchEnv struct {
	db     *gorm.DB
	e      *echo.Echo
	tenant string
	fake   *llmtest.Fake
	users  map[string]models.User
}

// newResearchEnv wires the real research and profile routes, RequirePermission
// and the RBAC permission check to a test database. Users: manager
// (profiles.view, profiles.manage, system.settings), viewer (profiles.view),
// guest (nothing).
func newResearchEnv(t *testing.T) *researchEnv {
	t.Helper()
	tdb := testdb.New(t)
	ctx := context.Background()
	var schema string
	if err := tdb.Raw("SELECT current_schema()").Scan(&schema).Error; err != nil {
		t.Fatal(err)
	}
	dsn := testdb.URL(t)
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	dsn += sep + "search_path=" + schema
	if err := profiles.Migrate(tdb, nil); err != nil {
		t.Fatal(err)
	}
	if err := proposals.Migrate(tdb); err != nil {
		t.Fatal(err)
	}
	if err := captures.Migrate(tdb); err != nil {
		t.Fatal(err)
	}
	if err := llm.Migrate(tdb); err != nil {
		t.Fatal(err)
	}
	if err := agents.Migrate(ctx, tdb, dsn); err != nil {
		t.Fatal(err)
	}
	if err := research.Migrate(tdb); err != nil {
		t.Fatal(err)
	}
	tenant := uuid.NewString()
	users := map[string]models.User{
		"manager": testdb.User(t, tdb, tenant, "manager"),
		"viewer":  testdb.User(t, tdb, tenant, "viewer"),
		"guest":   testdb.User(t, tdb, tenant, "guest"),
	}
	grant := func(code string, roles ...string) {
		perm := models.Permission{TenantID: tenant, Code: code, Description: "x"}
		if err := tdb.Create(&perm).Error; err != nil {
			t.Fatal(err)
		}
		for _, r := range roles {
			if err := tdb.Exec(`INSERT INTO role_permissions (role_id, permission_id, tenant_id)
				SELECT r.id, ?, r.tenant_id FROM roles r WHERE r.slug = ? AND r.tenant_id = ?`, perm.ID, r, tenant).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	grant(profiles.PermView, "manager", "viewer")
	grant(profiles.PermManage, "manager")
	grant(research.PermPEP)
	grant(research.PermSettings, "manager")

	fake := llmtest.New()
	reg := agents.NewRegistry()
	if err := tools.Register(reg, tools.Deps{}); err != nil {
		t.Fatal(err)
	}
	props := &proposals.Service{HasPermission: proposals.CheckPermission}
	eng := &agents.Engine{Registry: reg, LLM: fake, Models: llm.DefaultRoles(), Proposals: props, HasPermission: proposals.CheckPermission}
	if err := eng.OpenQueue(ctx, tdb, agents.QueueConfig{DSN: dsn}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.StopWorkers(context.Background()) })
	svc := research.New(research.DefaultConfig(), eng)
	if err := svc.Register(); err != nil {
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
			c.Set("tenant_id", tenant)
			c.Set("tenantID", tenant)
			c.Set("user", &u)
			c.Set("db", tdb.Where("tenant_id = ?", tenant).Session(&gorm.Session{NewDB: false}))
			return next(c)
		}
	})
	r := &Router{}
	ph := profiles.NewHandler()
	ph.OnCompanyCreated = svc.OnCompanyCreated
	r.setupProfileRoutes(api, ph)
	r.SetupResearchRoutes(api, research.NewHandler(svc))
	return &researchEnv{db: tdb, e: e, tenant: tenant, fake: fake, users: users}
}

func (v *researchEnv) do(t *testing.T, user, method, path, body string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Test-User", user)
	rec := httptest.NewRecorder()
	v.e.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func dataOf(body map[string]any) map[string]any {
	d, _ := body["data"].(map[string]any)
	return d
}

func TestResearchRoutes(t *testing.T) {
	v := newResearchEnv(t)

	// creating a company through the API starts a report in the background
	code, body := v.do(t, "manager", http.MethodPost, "/api/v1/profiles/companies", `{"name":"Mukuba Mining Ltd","website":"https://mukuba.example.com"}`)
	if code != http.StatusCreated {
		t.Fatalf("create company: %d %v", code, body)
	}
	company, _ := dataOf(body)["company"].(map[string]any)
	companyID, _ := company["id"].(string)
	deadline := time.Now().Add(15 * time.Second)
	var rep models.ResearchReport
	for {
		var linked int64
		if err := v.db.Where("tenant_id = ? AND company_id = ?", v.tenant, companyID).Take(&rep).Error; err == nil {
			v.db.Model(&models.ResearchSection{}).Where("report_id = ? AND run_id IS NOT NULL", rep.ID).Count(&linked)
			if linked == 5 {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("no started report after company create")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if rep.Trigger != research.TriggerCompanyCreated {
		t.Fatalf("auto report: %+v", rep)
	}
	base := "/api/v1/research/companies/" + companyID

	// overview: viewer may read, guest may not
	code, body = v.do(t, "viewer", http.MethodGet, base, "")
	ov := dataOf(body)
	report, _ := ov["report"].(map[string]any)
	if code != http.StatusOK || ov["available"] != true || ov["can_start"] != false || report == nil || len(report["sections"].([]any)) != 6 ||
		report["status"] != research.ReportRunning || report["can_cancel"] != false {
		t.Fatalf("viewer overview: %d %v", code, body)
	}
	if code, _ = v.do(t, "guest", http.MethodGet, base, ""); code != http.StatusForbidden {
		t.Fatalf("guest overview: %d", code)
	}
	if code, _ = v.do(t, "viewer", http.MethodGet, "/api/v1/research/companies/"+uuid.NewString(), ""); code != http.StatusNotFound {
		t.Fatalf("unknown company: %d", code)
	}

	// start: needs profiles.manage, a reason, and no unfinished report
	if code, _ = v.do(t, "viewer", http.MethodPost, base+"/runs", `{"reason":"x"}`); code != http.StatusForbidden {
		t.Fatalf("viewer start: %d", code)
	}
	if code, body = v.do(t, "manager", http.MethodPost, base+"/runs", `{"reason":"","focus":""}`); code != http.StatusBadRequest {
		t.Fatalf("no reason: %d %v", code, body)
	}
	if code, body = v.do(t, "manager", http.MethodPost, base+"/runs", `{"reason":"check","focus":"new mine"}`); code != http.StatusConflict {
		t.Fatalf("start while running: %d %v", code, body)
	}

	// one section's log
	sec := report["sections"].([]any)[1].(map[string]any)
	code, body = v.do(t, "viewer", http.MethodGet, "/api/v1/research/runs/"+sec["run_id"].(string), "")
	if d := dataOf(body); code != http.StatusOK || d["run"] == nil || d["steps"] == nil {
		t.Fatalf("get run: %d %v", code, body)
	}
	if code, _ = v.do(t, "manager", http.MethodGet, "/api/v1/research/runs/"+uuid.NewString(), ""); code != http.StatusNotFound {
		t.Fatalf("unknown run: %d", code)
	}
	if code, _ = v.do(t, "manager", http.MethodPost, "/api/v1/research/runs/"+sec["run_id"].(string)+"/cancel", ""); code != http.StatusNotFound && code != http.StatusMethodNotAllowed {
		t.Fatalf("run cancel route must be gone: %d", code)
	}

	// report and cancel
	reportPath := "/api/v1/research/reports/" + rep.ID.String()
	if code, body = v.do(t, "viewer", http.MethodGet, reportPath, ""); code != http.StatusOK || dataOf(body)["trigger"] != research.TriggerCompanyCreated {
		t.Fatalf("get report: %d %v", code, body)
	}
	if code, _ = v.do(t, "viewer", http.MethodPost, reportPath+"/cancel", ""); code != http.StatusForbidden {
		t.Fatalf("viewer cancel: %d", code)
	}
	code, body = v.do(t, "manager", http.MethodPost, reportPath+"/cancel", "")
	if code != http.StatusOK || dataOf(body)["status"] != research.ReportCancelled || dataOf(body)["message"] == "" {
		t.Fatalf("cancel: %d %v", code, body)
	}
	if code, _ = v.do(t, "manager", http.MethodPost, reportPath+"/cancel", ""); code != http.StatusConflict {
		t.Fatalf("cancel twice: %d", code)
	}

	// a manual start now succeeds
	code, body = v.do(t, "manager", http.MethodPost, base+"/runs", `{"reason":"check","focus":"new mine"}`)
	if d := dataOf(body); code != http.StatusOK || d["status"] != research.ReportRunning || d["focus"] != "new mine" || d["can_cancel"] != true ||
		len(d["sections"].([]any)) != 6 {
		t.Fatalf("start: %d %v", code, body)
	}

	// settings: everyone with profiles.view reads, system.settings writes
	if code, body = v.do(t, "viewer", http.MethodGet, "/api/v1/research/settings", ""); code != http.StatusOK || dataOf(body)["can_edit"] != false {
		t.Fatalf("viewer settings: %d %v", code, body)
	}
	if code, _ = v.do(t, "viewer", http.MethodPut, "/api/v1/research/settings", `{"about":"x"}`); code != http.StatusForbidden {
		t.Fatalf("viewer put settings: %d", code)
	}
	if code, _ = v.do(t, "manager", http.MethodPut, "/api/v1/research/settings", `{"about":"`+strings.Repeat("a", 2001)+`"}`); code != http.StatusBadRequest {
		t.Fatalf("long about: %d", code)
	}
	code, body = v.do(t, "manager", http.MethodPut, "/api/v1/research/settings", `{"about":"We sell water pumps."}`)
	if code != http.StatusOK || dataOf(body)["about"] != "We sell water pumps." || dataOf(body)["can_edit"] != true {
		t.Fatalf("put settings: %d %v", code, body)
	}

	// no model client: 503 on start, unavailable in the overview
	v.fake.SetConfigured(false)
	code, body = v.do(t, "manager", http.MethodPost, "/api/v1/profiles/companies", `{"name":"Kafue Copper Ltd"}`)
	if code != http.StatusCreated {
		t.Fatalf("create while unavailable must still work: %d %v", code, body)
	}
	other, _ := dataOf(body)["company"].(map[string]any)["id"].(string)
	if code, _ = v.do(t, "manager", http.MethodPost, "/api/v1/research/companies/"+other+"/runs", `{"reason":"x"}`); code != http.StatusServiceUnavailable {
		t.Fatalf("unavailable start: %d", code)
	}
	code, body = v.do(t, "manager", http.MethodGet, "/api/v1/research/companies/"+other, "")
	if code != http.StatusOK || dataOf(body)["available"] != false || dataOf(body)["unavailable_reason"] == "" || dataOf(body)["report"] != nil {
		t.Fatalf("unavailable overview: %d %v", code, body)
	}
	time.Sleep(200 * time.Millisecond)
	var n int64
	v.db.Model(&models.ResearchReport{}).Where("company_id = ?", other).Count(&n)
	if n != 0 {
		t.Fatal("no report may start while research is unavailable")
	}
}
