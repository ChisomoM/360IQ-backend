package maker_checker_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	appdb "backend/db"
	"backend/internal/testdb"
	"backend/models"
	mc "backend/modules/maker_checker"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

const (
	tenantA = "tenant-a"
	tenantB = "tenant-b"
)

func newDB(t *testing.T) *gorm.DB {
	t.Helper()
	db := testdb.NewBase(t)
	if err := mc.Migrate(db); err != nil {
		t.Fatal(err)
	}
	if err := mc.Migrate(db); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	if err := appdb.RegisterTenantCallbacks(db); err != nil {
		t.Fatal(err)
	}
	return db
}

// scoped is the db the tenant middleware hands to handlers.
func scoped(db *gorm.DB, tenant string) *gorm.DB { return appdb.ScopeToTenant(db, tenant) }

func as(u models.User) mc.Actor { return mc.Actor{TenantID: u.TenantID, UserID: u.ID} }

func wantErr(t *testing.T, err, kind error, what string) {
	t.Helper()
	if !errors.Is(err, kind) {
		t.Fatalf("%s: want %v, got %v", what, kind, err)
	}
}

// call runs one handler the way the router does, with what the JWT and tenant
// middleware put in the context.
func call(t *testing.T, db *gorm.DB, user models.User, fn func(echo.Context) error, method, body string, params ...string) *httptest.ResponseRecorder {
	t.Helper()
	e := echo.New()
	e.GET("/:a/:b", func(echo.Context) error { return nil }) // makes room for path params
	req := httptest.NewRequest(method, "/", strings.NewReader(body))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	var names, values []string
	for i := 0; i+1 < len(params); i += 2 {
		names, values = append(names, params[i]), append(values, params[i+1])
	}
	c.SetParamNames(names...)
	c.SetParamValues(values...)
	c.Set("db", scoped(db, user.TenantID))
	c.Set("tenantID", user.TenantID)
	c.Set("user_id", user.ID.String())
	c.Set("user", &user)
	if err := fn(c); err != nil {
		t.Fatal(err)
	}
	return rec
}

func wantCode(t *testing.T, rec *httptest.ResponseRecorder, code int, what string) {
	t.Helper()
	if rec.Code != code {
		t.Fatalf("%s: %d %s, want %d", what, rec.Code, rec.Body.String(), code)
	}
}

func data(t *testing.T, rec *httptest.ResponseRecorder, v interface{}) {
	t.Helper()
	var out struct {
		Status int             `json:"status"`
		Data   json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Status != 0 {
		t.Fatalf("status %d: %s", out.Status, rec.Body.String())
	}
	if err := json.Unmarshal(out.Data, v); err != nil {
		t.Fatal(err)
	}
}

func rule(t *testing.T, db *gorm.DB, tenant, code string, required int, approver string) *models.MakerCheckerRule {
	t.Helper()
	r, err := mc.CreateRule(scoped(db, tenant), tenant, mc.RuleInput{Name: code + " rule", ActionCode: code, RequiredApprovals: required, ApproverSlug: approver})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func request(t *testing.T, db *gorm.DB, maker models.User, code string) *models.MakerCheckerRequest {
	t.Helper()
	r, err := mc.CreateRequest(scoped(db, maker.TenantID), as(maker), mc.RequestInput{ActionCode: code, ResourceType: "user"})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestRulesAreTenantScoped(t *testing.T) {
	db := newDB(t)
	admin := testdb.User(t, db, tenantA, "admin")
	outsider := testdb.User(t, db, tenantB, "admin")
	h := mc.NewHandler()

	// over HTTP: the tenant comes from the request, not the body; is_active false is kept
	rec := call(t, db, admin, h.CreateRule, http.MethodPost,
		`{"tenant_id":"tenant-b","id":"`+uuid.NewString()+`","name":" User deletion ","action_code":"user.delete","required_approvals":2,"approver_slug":"admin","is_active":false}`)
	wantCode(t, rec, http.StatusCreated, "create rule")
	var wire map[string]interface{}
	data(t, rec, &wire)
	for _, k := range []string{"id", "name", "action_code", "resource", "action", "required_approvals", "approver_slug", "is_active"} {
		if _, ok := wire[k]; !ok {
			t.Fatalf("the rule JSON has no %q: %v", k, wire)
		}
	}
	if wire["resource"] != "user" || wire["action"] != "delete" || wire["is_active"] != false || wire["name"] != "User deletion" {
		t.Fatalf("created rule: %v", wire)
	}
	id := uuid.MustParse(wire["id"].(string))
	var stored models.MakerCheckerRule
	db.First(&stored, "id = ?", id)
	if stored.TenantID != tenantA || stored.IsActive || stored.RequiredApprovals != 2 {
		t.Fatalf("stored rule: tenant %q active %v approvals %d", stored.TenantID, stored.IsActive, stored.RequiredApprovals)
	}

	// validation
	_, err := mc.CreateRule(db, tenantA, mc.RuleInput{Name: "x", ActionCode: "user.delete", RequiredApprovals: 1, ApproverSlug: "admin"})
	wantErr(t, err, mc.ErrConflict, "a second rule for the same action")
	_, err = mc.CreateRule(db, tenantA, mc.RuleInput{Name: "x", ActionCode: "user.create", RequiredApprovals: 6, ApproverSlug: "admin"})
	wantErr(t, err, mc.ErrInvalid, "six approvals")
	_, err = mc.CreateRule(db, tenantA, mc.RuleInput{Name: "x", ActionCode: "", RequiredApprovals: 1, ApproverSlug: "admin"})
	wantErr(t, err, mc.ErrInvalid, "no action code")
	_, err = mc.CreateRule(db, tenantA, mc.RuleInput{Name: "x", ActionCode: "user.create", RequiredApprovals: 1, ApproverSlug: "no-such-role"})
	wantErr(t, err, mc.ErrInvalid, "an approver role the tenant does not have")
	if _, err := mc.CreateRule(db, tenantB, mc.RuleInput{Name: "B's", ActionCode: "user.delete", RequiredApprovals: 1, ApproverSlug: "admin"}); err != nil {
		t.Fatalf("the same action in another tenant: %v", err)
	}
	second := rule(t, db, tenantA, "document.delete", 1, "admin")

	// list
	list, err := mc.ListRules(scoped(db, tenantA), tenantA, mc.RuleFilter{})
	if err != nil || len(list) != 2 || list[0].ID != second.ID || list[0].Resource != "document" {
		t.Fatalf("tenant A lists %d rules (%v)", len(list), err)
	}
	active := true
	if l, _ := mc.ListRules(db, tenantA, mc.RuleFilter{IsActive: &active}); len(l) != 1 || l[0].ID != second.ID {
		t.Fatalf("active filter: %d", len(l))
	}
	if l, _ := mc.ListRules(db, tenantA, mc.RuleFilter{ActionCode: "user.delete"}); len(l) != 1 || l[0].ID != id {
		t.Fatalf("action filter: %d", len(l))
	}
	rec = call(t, db, outsider, h.GetRules, http.MethodGet, "")
	var bRules []models.MakerCheckerRule
	data(t, rec, &bRules)
	if len(bRules) != 1 || bRules[0].TenantID != tenantB {
		t.Fatalf("tenant B lists %d rules", len(bRules))
	}

	// toggle
	now, err := mc.ToggleRule(scoped(db, tenantA), tenantA, id)
	if err != nil || !now {
		t.Fatalf("toggle on: %v %v", now, err)
	}
	rec = call(t, db, admin, h.ToggleRule, http.MethodPost, "", "ruleId", id.String())
	wantCode(t, rec, http.StatusOK, "toggle over HTTP")
	if got, _ := mc.GetRule(db, tenantA, id); got.IsActive {
		t.Fatalf("toggled twice, still active")
	}

	// update: the frontend sends the whole rule
	rec = call(t, db, admin, h.UpdateRule, http.MethodPut,
		`{"tenant_id":"tenant-b","id":"`+uuid.NewString()+`","name":"Delete users","action_code":"user.delete","required_approvals":3,"approver_slug":"admin","is_active":true,"resource":"x","action":"y"}`, "ruleId", id.String())
	wantCode(t, rec, http.StatusOK, "update over HTTP")
	got, _ := mc.GetRule(db, tenantA, id)
	if got.TenantID != tenantA || got.ID != id || got.Name != "Delete users" || got.RequiredApprovals != 3 || !got.IsActive {
		t.Fatalf("after update: %+v", got)
	}
	rec = call(t, db, admin, h.UpdateRule, http.MethodPut, `{"required_approvals":0}`, "ruleId", id.String())
	wantCode(t, rec, http.StatusBadRequest, "zero approvals")
	wantErr(t, mc.UpdateRule(db, tenantA, id, mc.RulePatch{ActionCode: &second.ActionCode}), mc.ErrConflict, "moving onto a taken action")

	// another tenant gets a 404 for every rule call
	_, err = mc.GetRule(db, tenantB, id)
	wantErr(t, err, mc.ErrNotFound, "tenant B reading")
	_, err = mc.ToggleRule(db, tenantB, id)
	wantErr(t, err, mc.ErrNotFound, "tenant B toggling")
	n := 1
	wantErr(t, mc.UpdateRule(db, tenantB, id, mc.RulePatch{RequiredApprovals: &n}), mc.ErrNotFound, "tenant B updating")
	wantErr(t, mc.DeleteRule(db, tenantB, id), mc.ErrNotFound, "tenant B deleting")
	for name, fn := range map[string]func(echo.Context) error{"get": h.GetRuleByID, "toggle": h.ToggleRule, "update": h.UpdateRule, "delete": h.DeleteRule} {
		rec = call(t, db, outsider, fn, http.MethodPost, `{"name":"hijacked"}`, "ruleId", id.String())
		wantCode(t, rec, http.StatusNotFound, "tenant B "+name+" over HTTP")
	}
	if got, _ := mc.GetRule(db, tenantA, id); got.Name != "Delete users" || !got.IsActive {
		t.Fatalf("tenant B changed the rule: %+v", got)
	}

	// delete, then the action can get a new rule
	rec = call(t, db, admin, h.DeleteRule, http.MethodDelete, "", "ruleId", id.String())
	wantCode(t, rec, http.StatusOK, "delete over HTTP")
	_, err = mc.GetRule(db, tenantA, id)
	wantErr(t, err, mc.ErrNotFound, "reading a deleted rule")
	wantErr(t, mc.DeleteRule(db, tenantA, id), mc.ErrNotFound, "deleting twice")
	if l, _ := mc.ListRules(db, tenantA, mc.RuleFilter{}); len(l) != 1 {
		t.Fatalf("after delete tenant A lists %d rules", len(l))
	}
	rule(t, db, tenantA, "user.delete", 1, "admin")
}

func TestRequestApprovalFlow(t *testing.T) {
	db := newDB(t)
	maker := testdb.User(t, db, tenantA, "admin") // holds the approver role: self-approval must still fail
	c1 := testdb.User(t, db, tenantA, "admin")
	c2 := testdb.User(t, db, tenantA, "admin")
	c3 := testdb.User(t, db, tenantA, "admin")
	clerk := testdb.User(t, db, tenantA, "user")
	outsider := testdb.User(t, db, tenantB, "admin")
	rule(t, db, tenantA, "user.delete", 2, "admin")
	h := mc.NewHandler()

	// over HTTP: tenant, initiator and status come from the server
	rec := call(t, db, maker, h.CreateRequest, http.MethodPost,
		`{"tenant_id":"tenant-b","initiator_user_id":"`+c1.ID.String()+`","status":"approved","action_code":"user.delete","resource_type":"user","resource_id":"`+clerk.ID.String()+`","request_data":{"user_id":"`+clerk.ID.String()+`"},"reason":"left"}`)
	wantCode(t, rec, http.StatusCreated, "create request")
	var created models.MakerCheckerRequest
	data(t, rec, &created)
	var req models.MakerCheckerRequest
	db.First(&req, "id = ?", created.ID)
	if req.TenantID != tenantA || req.InitiatorUserID != maker.ID || req.Status != models.MCRequestPending || req.ResourceID == nil || !strings.Contains(req.RequestData, clerk.ID.String()) {
		t.Fatalf("stored request: %+v", req)
	}
	if created.Resource != "user" || created.Action != "delete" {
		t.Fatalf("created request JSON: resource %q action %q", created.Resource, created.Action)
	}
	rec = call(t, db, maker, h.CreateRequest, http.MethodPost, `{"action_code":"user.delete"}`)
	wantCode(t, rec, http.StatusCreated, "a request without request_data")
	_, err := mc.CreateRequest(db, as(maker), mc.RequestInput{ActionCode: "user.create"})
	wantErr(t, err, mc.ErrInvalid, "an action without a rule")
	_, err = mc.CreateRequest(db, as(outsider), mc.RequestInput{ActionCode: "user.delete"})
	wantErr(t, err, mc.ErrInvalid, "an action whose rule is in another tenant")

	// who may approve
	_, err = mc.ApproveRequest(db, as(maker), req.ID, "")
	wantErr(t, err, mc.ErrForbidden, "self-approval")
	rec = call(t, db, maker, h.ApproveRequest, http.MethodPost, `{"comment":"mine"}`, "requestId", req.ID.String())
	wantCode(t, rec, http.StatusForbidden, "self-approval over HTTP")
	_, err = mc.ApproveRequest(db, as(clerk), req.ID, "")
	wantErr(t, err, mc.ErrForbidden, "a role other than approver_slug")
	_, err = mc.ApproveRequest(db, as(outsider), req.ID, "")
	wantErr(t, err, mc.ErrNotFound, "another tenant approving")
	rec = call(t, db, outsider, h.ApproveRequest, http.MethodPost, `{}`, "requestId", req.ID.String())
	wantCode(t, rec, http.StatusNotFound, "another tenant approving over HTTP")
	rec = call(t, db, outsider, h.GetRequestByID, http.MethodGet, "", "requestId", req.ID.String())
	wantCode(t, rec, http.StatusNotFound, "another tenant reading")
	if l, _ := mc.ListRequests(scoped(db, tenantB), tenantB, mc.RequestFilter{}); len(l) != 0 {
		t.Fatalf("tenant B lists %d of tenant A's requests", len(l))
	}

	// up to the required count
	status, err := mc.ApproveRequest(scoped(db, tenantA), as(c1), req.ID, " fine ")
	if err != nil || status != models.MCRequestPending {
		t.Fatalf("first approval: %v %v", status, err)
	}
	_, err = mc.ApproveRequest(db, as(c1), req.ID, "")
	wantErr(t, err, mc.ErrConflict, "approving twice")
	rec = call(t, db, c1, h.ApproveRequest, http.MethodPost, `{}`, "requestId", req.ID.String())
	wantCode(t, rec, http.StatusConflict, "approving twice over HTTP")
	wantErr(t, mc.RejectRequest(db, as(c1), req.ID, ""), mc.ErrConflict, "rejecting after approving")
	rec = call(t, db, c1, h.ExecuteRequest, http.MethodPost, "", "requestId", req.ID.String())
	wantCode(t, rec, http.StatusBadRequest, "executing a pending request")

	rec = call(t, db, c2, h.ApproveRequest, http.MethodPost, `{"comment":"ok"}`, "requestId", req.ID.String())
	wantCode(t, rec, http.StatusOK, "second approval over HTTP")
	got, err := mc.GetRequest(db, tenantA, req.ID)
	if err != nil || got.Status != models.MCRequestApproved || len(got.Approvals) != 2 {
		t.Fatalf("after two approvals: %v %+v", err, got)
	}
	for _, a := range got.Approvals {
		if a.TenantID != tenantA || !a.Approved {
			t.Fatalf("approval %+v", a)
		}
	}
	_, err = mc.ApproveRequest(db, as(c3), req.ID, "")
	wantErr(t, err, mc.ErrInvalid, "approving a completed request")

	rec = call(t, db, outsider, h.ExecuteRequest, http.MethodPost, "", "requestId", req.ID.String())
	wantCode(t, rec, http.StatusNotFound, "another tenant executing")
	rec = call(t, db, c1, h.ExecuteRequest, http.MethodPost, "", "requestId", req.ID.String())
	wantCode(t, rec, http.StatusOK, "execute")
	got, _ = mc.GetRequest(db, tenantA, req.ID)
	if got.Status != models.MCRequestExecuted || got.ExecutedAt == nil {
		t.Fatalf("after execute: %+v", got)
	}

	// rejection closes a request at once
	other := request(t, db, maker, "user.delete")
	wantErr(t, mc.RejectRequest(db, as(maker), other.ID, ""), mc.ErrForbidden, "rejecting one's own request")
	wantErr(t, mc.RejectRequest(db, as(clerk), other.ID, ""), mc.ErrForbidden, "rejecting without the approver role")
	wantErr(t, mc.RejectRequest(db, as(outsider), other.ID, ""), mc.ErrNotFound, "another tenant rejecting")
	rec = call(t, db, c3, h.RejectRequest, http.MethodPost, `{"comment":"no"}`, "requestId", other.ID.String())
	wantCode(t, rec, http.StatusOK, "reject")
	got, _ = mc.GetRequest(db, tenantA, other.ID)
	if got.Status != models.MCRequestRejected || len(got.Approvals) != 1 || got.Approvals[0].Approved || got.Approvals[0].Comment != "no" {
		t.Fatalf("after reject: %+v", got)
	}
	_, err = mc.ApproveRequest(db, as(c1), other.ID, "")
	wantErr(t, err, mc.ErrInvalid, "approving a rejected request")

	// list and filters over HTTP
	rec = call(t, db, c1, h.GetRequests, http.MethodGet, "")
	var all []models.MakerCheckerRequest
	data(t, rec, &all)
	if len(all) != 3 {
		t.Fatalf("tenant A lists %d requests, want 3", len(all))
	}
	if l, _ := mc.ListRequests(db, tenantA, mc.RequestFilter{Status: "pending"}); len(l) != 1 {
		t.Fatalf("pending filter: %d", len(l))
	}
}

// Approvals that arrive together are taken one at a time: the request completes
// once, with exactly the required number of approvals.
func TestConcurrentApprovalsCompleteOnce(t *testing.T) {
	db := newDB(t)
	maker := testdb.User(t, db, tenantA, "user")
	checkers := make([]models.User, 6)
	for i := range checkers {
		checkers[i] = testdb.User(t, db, tenantA, "admin")
	}
	rule(t, db, tenantA, "user.delete", 2, "admin")

	race := func(actors []models.User, id uuid.UUID) (completed, pending, refused int, errs []error) {
		var mu sync.Mutex
		var wg sync.WaitGroup
		start := make(chan struct{})
		for _, a := range actors {
			wg.Add(1)
			go func(a models.User) {
				defer wg.Done()
				<-start
				status, err := mc.ApproveRequest(scoped(db, tenantA), as(a), id, "")
				mu.Lock()
				defer mu.Unlock()
				switch {
				case err != nil && (errors.Is(err, mc.ErrInvalid) || errors.Is(err, mc.ErrConflict)):
					refused++
				case err != nil:
					errs = append(errs, err)
				case status == models.MCRequestApproved:
					completed++
				default:
					pending++
				}
			}(a)
		}
		close(start)
		wg.Wait()
		return
	}

	for round := 0; round < 5; round++ {
		req := request(t, db, maker, "user.delete")
		completed, pending, refused, errs := race(checkers, req.ID)
		if len(errs) > 0 {
			t.Fatalf("round %d: unexpected errors %v", round, errs)
		}
		if completed != 1 || pending != 1 || refused != len(checkers)-2 {
			t.Fatalf("round %d: completed %d pending %d refused %d; want 1, 1, %d", round, completed, pending, refused, len(checkers)-2)
		}
		var approvals int64
		db.Model(&models.MakerCheckerApproval{}).Where("request_id = ?", req.ID).Count(&approvals)
		got, _ := mc.GetRequest(db, tenantA, req.ID)
		if approvals != 2 || got.Status != models.MCRequestApproved {
			t.Fatalf("round %d: %d approvals, status %s", round, approvals, got.Status)
		}
	}

	// one person sending the same approval several times at once counts once
	req := request(t, db, maker, "user.delete")
	same := []models.User{checkers[0], checkers[0], checkers[0], checkers[0]}
	completed, pending, refused, errs := race(same, req.ID)
	if len(errs) > 0 || completed != 0 || pending != 1 || refused != 3 {
		t.Fatalf("double approval at once: completed %d pending %d refused %d errs %v", completed, pending, refused, errs)
	}
	var approvals int64
	db.Model(&models.MakerCheckerApproval{}).Where("request_id = ?", req.ID).Count(&approvals)
	if approvals != 1 {
		t.Fatalf("one approver recorded %d approvals", approvals)
	}
}
