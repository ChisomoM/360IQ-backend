package agents_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"backend/internal/testdb"
	"backend/models"
	"backend/modules/agents"
	"backend/routes"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

type reportEnv struct {
	db     *gorm.DB
	e      *echo.Echo
	tenant string
	other  string
	users  map[string]models.User

	companyA, companyB                        models.Account
	runA, runB, runContact, runOther, runGone uuid.UUID
}

var reportNow = time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)

// newReportEnv wires the real report routes and RequirePermission to a test
// database with two tenants. In tenant one, boss holds system.settings and
// clerk holds only documents.read.
func newReportEnv(t *testing.T) *reportEnv {
	t.Helper()
	db := testdb.New(t)
	if err := db.AutoMigrate(&models.AICall{}, &models.AgentRun{}); err != nil {
		t.Fatal(err)
	}
	v := &reportEnv{db: db, tenant: uuid.NewString(), other: uuid.NewString()}
	v.users = map[string]models.User{
		"boss":  testdb.User(t, db, v.tenant, "admin"),
		"clerk": testdb.User(t, db, v.tenant, "user"),
		"super": testdb.User(t, db, v.tenant, "super_admin"),
		"rival": testdb.User(t, db, v.other, "admin"),
	}
	grant := func(tenant, code, role string) {
		perm := models.Permission{TenantID: tenant, Code: code, Description: "x"}
		if err := db.Create(&perm).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Exec(`INSERT INTO role_permissions (role_id, permission_id, tenant_id)
			SELECT r.id, ?, r.tenant_id FROM roles r WHERE r.slug = ? AND r.tenant_id = ?`, perm.ID, role, tenant).Error; err != nil {
			t.Fatal(err)
		}
	}
	grant(v.tenant, agents.PermAICosts, "admin")
	grant(v.tenant, "documents.read", "user")
	grant(v.other, agents.PermAICosts, "admin")

	create := func(row any) {
		t.Helper()
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	v.companyA = models.Account{TenantID: v.tenant, Name: "Alpha Ltd"}
	create(&v.companyA)
	v.companyB = models.Account{TenantID: v.tenant, Name: "Beta Ltd", MergedIntoID: &v.companyA.ID}
	create(&v.companyB)
	foreign := models.Account{TenantID: v.other, Name: "Foreign Ltd"}
	create(&foreign)

	run := func(tenant, kind string, subject *uuid.UUID, recorded int64) uuid.UUID {
		r := models.AgentRun{
			TenantBaseModel: models.TenantBaseModel{TenantID: tenant},
			Agent:           "research.company", Feature: "research", Status: "SUCCEEDED", StartedBy: uuid.New(),
			SubjectKind: kind, SubjectID: subject, Reason: "private reason", Input: `{"private":1}`,
			CostMicro: recorded, Spent: "{}", Budget: "{}",
		}
		create(&r)
		return r.ID
	}
	contact := uuid.New()
	v.runA = run(v.tenant, "ACCOUNT", &v.companyA.ID, 350)
	v.runB = run(v.tenant, "ACCOUNT", &v.companyB.ID, 70)
	v.runContact = run(v.tenant, "CONTACT", &contact, 40)
	// the other tenant's run names this tenant's company on purpose
	v.runOther = run(v.other, "ACCOUNT", &v.companyA.ID, 9000)
	v.runGone = uuid.New()

	call := func(tenant, feature, model string, runID *uuid.UUID, cost int64, daysAgo int, errKind string) {
		create(&models.AICall{
			TenantBaseModel: models.TenantBaseModel{TenantID: tenant},
			Feature:         feature, Model: model, RunID: runID, CostMicroUSD: cost, ErrorKind: errKind,
			InputTokens: 10, OutputTokens: 2, CacheReadTokens: 3, CacheWriteTokens: 1, WebSearches: 1,
			At: reportNow.AddDate(0, 0, -daysAgo),
		})
	}
	call(v.tenant, "research", "model-a", &v.runA, 100, 1, "")
	call(v.tenant, "research", "model-b", &v.runA, 200, 2, "retryable")
	call(v.tenant, "research", "model-a", &v.runA, 50, 60, "") // outside the default period
	call(v.tenant, "research", "model-a", &v.runB, 70, 3, "")
	call(v.tenant, "research", "model-a", &v.runContact, 40, 4, "")
	call(v.tenant, "documents.summarize", "model-a", nil, 5, 5, "")
	// a row naming another tenant's run: it must not pull that run's details in
	call(v.tenant, "stray", "model-a", &v.runOther, 1, 6, "")
	call(v.other, "research", "model-a", &v.runOther, 9000, 1, "")
	call("system", "research", "model-a", nil, 7777, 1, "")

	e := echo.New()
	api := e.Group("/api/v1", func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			u, ok := v.users[c.Request().Header.Get("X-Test-User")]
			if !ok {
				return echo.NewHTTPError(401, "Authentication required")
			}
			c.Set("user_id", u.ID.String())
			c.Set("tenantID", u.TenantID)
			c.Set("db", db.Where("tenant_id = ?", u.TenantID).Session(&gorm.Session{NewDB: false}))
			return next(c)
		}
	})
	h := agents.NewReportHandler()
	h.Now = func() time.Time { return reportNow }
	(&routes.Router{}).SetupReportRoutes(api, h)
	v.e = e
	return v
}

func (v *reportEnv) get(path, user string) (int, string) {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/ai-costs"+path, nil)
	if user != "" {
		req.Header.Set("X-Test-User", user)
	}
	rec := httptest.NewRecorder()
	v.e.ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

type reportBody struct {
	Data struct {
		TenantID     string              `json:"tenant_id"`
		From         time.Time           `json:"from"`
		To           time.Time           `json:"to"`
		Totals       map[string]int64    `json:"totals"`
		Unattributed agents.ReportTotals `json:"unattributed"`
		Items        []json.RawMessage   `json:"items"`
		Total        int64               `json:"total"`
		Limit        int                 `json:"limit"`
		Offset       int                 `json:"offset"`
	} `json:"data"`
}

func (v *reportEnv) ok(t *testing.T, path, user string) (reportBody, string) {
	t.Helper()
	code, body := v.get(path, user)
	if code != http.StatusOK {
		t.Fatalf("GET %s as %s: %d %s", path, user, code, body)
	}
	var out reportBody
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("bad json: %s", body)
	}
	return out, body
}

func reportItems[T any](t *testing.T, b reportBody) []T {
	t.Helper()
	out := make([]T, len(b.Data.Items))
	for i, raw := range b.Data.Items {
		if err := json.Unmarshal(raw, &out[i]); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func TestReportPermissions(t *testing.T) {
	v := newReportEnv(t)
	for _, p := range []string{"/tenant", "/features", "/companies", "/runs", "/runs/" + v.runA.String()} {
		if code, _ := v.get(p, ""); code != http.StatusUnauthorized {
			t.Errorf("%s without a user: %d", p, code)
		}
		if code, _ := v.get(p, "clerk"); code != http.StatusForbidden {
			t.Errorf("%s as clerk: %d", p, code)
		}
		for _, u := range []string{"boss", "super"} {
			if code, body := v.get(p, u); code != http.StatusOK {
				t.Errorf("%s as %s: %d %s", p, u, code, body)
			}
		}
	}
}

func TestReportTotalsAreTenantScoped(t *testing.T) {
	v := newReportEnv(t)
	b, body := v.ok(t, "/tenant", "boss")
	// 100 + 200 + 70 + 40 + 5 + 1; not the old call, the other tenant or "system"
	want := map[string]int64{"runs": 4, "calls": 6, "failed_calls": 1, "input_tokens": 60, "output_tokens": 12,
		"cache_read_tokens": 18, "cache_write_tokens": 6, "web_searches": 6, "web_fetches": 0, "cost_micro_usd": 416}
	for k, n := range want {
		if got, ok := b.Data.Totals[k]; !ok || got != n {
			t.Errorf("%s = %d, want %d (%s)", k, got, n, body)
		}
	}
	if b.Data.TenantID != v.tenant || !b.Data.To.Equal(reportNow) || !b.Data.From.Equal(reportNow.AddDate(0, 0, -30)) {
		t.Errorf("scope and period: %+v", b.Data)
	}

	// a tenant cannot be chosen by parameter
	b, _ = v.ok(t, "/tenant?tenant_id="+v.other, "boss")
	if b.Data.TenantID != v.tenant || b.Data.Totals["cost_micro_usd"] != 416 {
		t.Errorf("tenant parameter must be ignored: %+v", b.Data)
	}
	b, _ = v.ok(t, "/tenant", "rival")
	if b.Data.Totals["cost_micro_usd"] != 9000 || b.Data.Totals["calls"] != 1 {
		t.Errorf("other tenant: %+v", b.Data.Totals)
	}
	// a wider period includes the old call
	b, _ = v.ok(t, "/tenant?from=2026-09-01&to=2026-11-29", "boss")
	if b.Data.Totals["cost_micro_usd"] != 466 || !b.Data.To.Equal(time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("wide period: %+v", b.Data)
	}
	// an empty period gives zeros
	b, _ = v.ok(t, "/tenant?from=2020-01-01&to=2020-01-31", "boss")
	if b.Data.Totals["cost_micro_usd"] != 0 || b.Data.Totals["calls"] != 0 {
		t.Errorf("empty period: %+v", b.Data.Totals)
	}
}

func TestReportFeaturesAndRuns(t *testing.T) {
	v := newReportEnv(t)
	b, _ := v.ok(t, "/features", "boss")
	f := reportItems[agents.ReportFeatureCost](t, b)
	if b.Data.Total != 3 || len(f) != 3 || f[0].Feature != "research" || f[0].CostMicroUSD != 410 || f[0].Runs != 3 ||
		f[1].Feature != "documents.summarize" || f[1].Runs != 0 || f[2].Feature != "stray" {
		t.Fatalf("features: %+v", f)
	}
	b, _ = v.ok(t, "/features?limit=1&offset=1", "boss")
	f = reportItems[agents.ReportFeatureCost](t, b)
	if b.Data.Total != 3 || b.Data.Limit != 1 || b.Data.Offset != 1 || len(f) != 1 || f[0].Feature != "documents.summarize" {
		t.Fatalf("features page: %+v", b.Data)
	}

	b, body := v.ok(t, "/runs", "boss")
	runs := reportItems[agents.ReportRunCost](t, b)
	if b.Data.Total != 4 || len(runs) != 4 {
		t.Fatalf("runs: %d %s", b.Data.Total, body)
	}
	a := runs[0] // latest call first
	if a.RunID != v.runA || !a.RunFound || a.CostMicroUSD != 300 || a.Calls != 2 || a.FailedCalls != 1 ||
		a.RunRecordedCostMicroUSD != 350 || a.SubjectKind != "ACCOUNT" || a.SubjectID == nil || *a.SubjectID != v.companyA.ID {
		t.Errorf("run A: %+v", a)
	}
	stray := runs[3]
	if stray.RunID != v.runOther || stray.RunFound || stray.Agent != "" || stray.SubjectID != nil || stray.RunRecordedCostMicroUSD != 0 || stray.CostMicroUSD != 1 {
		t.Errorf("another tenant's run details leaked: %+v", stray)
	}
	if strings.Contains(body, "private") {
		t.Errorf("reason or input in a cost view: %s", body)
	}
	b, _ = v.ok(t, "/runs?limit=5000", "boss")
	if b.Data.Limit != agents.ReportMaxLimit {
		t.Errorf("limit must be capped: %d", b.Data.Limit)
	}

	code, body := v.get("/runs/"+v.runA.String(), "boss")
	var one struct {
		Data agents.ReportRunDetail `json:"data"`
	}
	if err := json.Unmarshal([]byte(body), &one); err != nil || code != http.StatusOK {
		t.Fatalf("run: %d %s", code, body)
	}
	d := one.Data // the whole run, including the old call
	if d.CostMicroUSD != 350 || d.Calls != 3 || len(d.Models) != 2 || d.Models[0].Model != "model-b" || d.Models[0].CostMicroUSD != 200 || d.Models[1].CostMicroUSD != 150 {
		t.Errorf("run detail: %+v", d)
	}
	for _, id := range []string{v.runOther.String(), v.runGone.String(), "nope"} {
		if code, body := v.get("/runs/"+id, "boss"); code != http.StatusNotFound {
			t.Errorf("run %s: %d %s", id, code, body)
		}
	}
}

func TestReportCompanies(t *testing.T) {
	v := newReportEnv(t)
	b, body := v.ok(t, "/companies", "boss")
	c := reportItems[agents.ReportCompanyCost](t, b)
	if b.Data.Total != 2 || len(c) != 2 {
		t.Fatalf("companies: %s", body)
	}
	if c[0].CompanyID != v.companyA.ID || c[0].CompanyName != "Alpha Ltd" || !c[0].CompanyFound || c[0].CostMicroUSD != 300 || c[0].Runs != 1 || c[0].MergedIntoCompanyID != nil {
		t.Errorf("company A: %+v", c[0])
	}
	if c[1].CompanyID != v.companyB.ID || c[1].CostMicroUSD != 70 || c[1].MergedIntoCompanyID == nil || *c[1].MergedIntoCompanyID != v.companyA.ID {
		t.Errorf("company B: %+v", c[1])
	}
	// the contact run, the call with no run and the stray row
	if u := b.Data.Unattributed; u.CostMicroUSD != 46 || u.Calls != 3 {
		t.Errorf("unattributed: %+v", u)
	}
	// the other tenant sees its own run, without this tenant's company name
	b, body = v.ok(t, "/companies", "rival")
	c = reportItems[agents.ReportCompanyCost](t, b)
	if len(c) != 1 || c[0].CompanyFound || c[0].CompanyName != "" || c[0].CostMicroUSD != 9000 || strings.Contains(body, "Alpha") {
		t.Errorf("cross-tenant company: %s", body)
	}
}

func TestReportQueryLimits(t *testing.T) {
	v := newReportEnv(t)
	for _, q := range []string{
		"from=yesterday", "to=29-11-2026", "from=2026-11-30&to=2026-11-01", "from=2027-01-01",
		"from=2024-01-01&to=2026-01-01", "limit=0", "limit=-1", "limit=ten", "offset=-1", "offset=100001", "offset=x",
	} {
		if code, body := v.get("/runs?"+q, "boss"); code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", q, code, body)
		}
	}
	for _, q := range []string{"from=2025-11-29&to=2026-11-29", "from=2026-11-01T00:00:00Z&to=2026-11-29T00:00:00%2B02:00"} {
		if code, body := v.get("/runs?"+q, "boss"); code != http.StatusOK {
			t.Errorf("%s: %d %s", q, code, body)
		}
	}
}
