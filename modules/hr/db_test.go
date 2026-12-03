package hr_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"backend/internal/testdb"
	"backend/models"
	"backend/modules/hr"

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
	if err := hr.Migrate(db); err != nil {
		t.Fatal(err)
	}
	return db
}

// scoped is the db the tenant middleware hands to handlers.
func scoped(db *gorm.DB, tenant string) *gorm.DB {
	return db.Where("tenant_id = ?", tenant).Session(&gorm.Session{NewDB: false})
}

func staff(u models.User) hr.Actor   { return hr.Actor{TenantID: u.TenantID, UserID: u.ID} }
func manager(u models.User) hr.Actor { return hr.Actor{TenantID: u.TenantID, UserID: u.ID, ManageLeave: true} }

func wantErr(t *testing.T, err, kind error, what string) {
	t.Helper()
	if !errors.Is(err, kind) {
		t.Fatalf("%s: want %v, got %v", what, kind, err)
	}
}

// call runs one handler the way the router does, with what the JWT and tenant
// middleware put in the context.
func call(t *testing.T, db *gorm.DB, tenant string, user models.User, fn func(echo.Context) error, method, body string, params ...string) *httptest.ResponseRecorder {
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
	c.Set("db", scoped(db, tenant))
	c.Set("tenantID", tenant)
	c.Set("user_id", user.ID.String())
	c.Set("user", &user)
	if err := fn(c); err != nil {
		t.Fatal(err)
	}
	return rec
}

// The tenant middleware hands handlers a db scoped with WHERE tenant_id = ?,
// which filters reads but does not fill tenant_id on create. A leave request
// made through the API must come back in the list of the same tenant.
func TestLeaveRequestIsSavedInTheCallersTenant(t *testing.T) {
	db := newDB(t)
	u := testdb.User(t, db, tenantA, "user")
	h := hr.NewHandler()

	rec := call(t, db, tenantA, u, h.CreateLeaveRequest, http.MethodPost,
		`{"tenant_id":"someone-else","staff_id":"`+uuid.NewString()+`","leave_type":"annual","start_date":"2026-12-14T00:00:00Z","end_date":"2026-12-18T00:00:00Z"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	var saved models.LeaveRequest
	db.First(&saved)
	if saved.TenantID != tenantA {
		t.Fatalf("saved in tenant %q, want %q (the body may not choose it)", saved.TenantID, tenantA)
	}
	if saved.StaffID != u.ID || saved.TotalDays != 5 || saved.Status != models.LeaveStatusPending {
		t.Fatalf("saved %+v: staff must be the caller, 5 days, pending", saved)
	}

	rec = call(t, db, tenantA, u, h.ListLeaveRequests, http.MethodGet, "")
	var out struct {
		Status int                   `json:"status"`
		Data   []models.LeaveRequest `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || out.Status != 0 || len(out.Data) != 1 {
		t.Fatalf("the list shows %d requests (%d), want the one just made", len(out.Data), rec.Code)
	}
}

func TestStaffProfilesAreTenantScoped(t *testing.T) {
	db := newDB(t)
	ua := testdb.User(t, db, tenantA, "user")
	ub := testdb.User(t, db, tenantB, "user")

	dept := models.Department{Name: "Finance", Code: "FIN", TenantID: tenantA}
	db.Create(&dept)
	db.Model(&models.User{}).Where("id = ?", ua.ID).Update("department_id", dept.ID)

	linked, err := hr.CreateStaffProfile(scoped(db, tenantA), tenantA, hr.StaffProfileInput{UserID: &ua.ID, FullName: "Linked", Email: "linked@example.com", EmploymentType: "permanent"})
	if err != nil {
		t.Fatal(err)
	}
	if linked.TenantID != tenantA || linked.ProfileStatus != models.ProfileStatusActive {
		t.Fatalf("linked profile: tenant %q status %q", linked.TenantID, linked.ProfileStatus)
	}
	offline, err := hr.CreateStaffProfile(scoped(db, tenantA), tenantA, hr.StaffProfileInput{FullName: "Offline", Email: "offline@example.com", NationalID: "N-1", EmploymentNumber: "E-1", ProfileStatus: "active"})
	if err != nil {
		t.Fatal(err)
	}
	if offline.ProfileStatus != models.ProfileStatusPendingAccount {
		t.Fatalf("a profile without a user is pending_account, got %q", offline.ProfileStatus)
	}
	_, err = hr.CreateStaffProfile(db, tenantA, hr.StaffProfileInput{UserID: &ub.ID, Email: "x@example.com", NationalID: "N-2", EmploymentNumber: "E-2"})
	wantErr(t, err, hr.ErrInvalid, "linking a user of another tenant")
	_, err = hr.CreateStaffProfile(db, tenantA, hr.StaffProfileInput{Email: "linked@example.com", NationalID: "N-3", EmploymentNumber: "E-3"})
	wantErr(t, err, hr.ErrConflict, "a second profile with the same email")

	list, err := hr.ListStaffProfiles(scoped(db, tenantA), tenantA, hr.StaffFilter{})
	if err != nil || len(list) != 2 {
		t.Fatalf("tenant A lists %d profiles (%v), want 2", len(list), err)
	}
	// the department filter joins users; the scoped db must not make tenant_id ambiguous
	list, err = hr.ListStaffProfiles(scoped(db, tenantA), tenantA, hr.StaffFilter{DepartmentID: &dept.ID})
	if err != nil || len(list) != 1 || list[0].ID != linked.ID || list[0].User == nil {
		t.Fatalf("department filter: %d profiles, %v", len(list), err)
	}
	list, _ = hr.ListStaffProfiles(scoped(db, tenantB), tenantB, hr.StaffFilter{})
	if len(list) != 0 {
		t.Fatalf("tenant B sees %d of tenant A's profiles", len(list))
	}

	got, err := hr.GetStaffProfile(db, tenantA, linked.ID)
	if err != nil || got.User == nil || got.User.ID != ua.ID {
		t.Fatalf("get: %v", err)
	}
	if me, err := hr.GetStaffProfileByUser(db, tenantA, ua.ID); err != nil || me.ID != linked.ID {
		t.Fatalf("own profile: %v", err)
	}
	_, err = hr.GetStaffProfile(db, tenantB, linked.ID)
	wantErr(t, err, hr.ErrNotFound, "tenant B reading tenant A's profile")

	name := "Changed by B"
	err = hr.UpdateStaffProfile(db, tenantB, linked.ID, hr.StaffProfilePatch{FullName: &name})
	wantErr(t, err, hr.ErrNotFound, "tenant B changing tenant A's profile")

	// over HTTP: a patch cannot move the profile to another tenant
	h := hr.NewHandler()
	rec := call(t, db, tenantA, ua, h.UpdateStaffProfile, http.MethodPatch,
		`{"tenant_id":"tenant-b","full_name":"Renamed","contract_end_date":"2027-01-31T00:00:00Z","user":{"id":"x"}}`, "id", linked.ID.String())
	if rec.Code != http.StatusOK {
		t.Fatalf("patch: %d %s", rec.Code, rec.Body.String())
	}
	got, _ = hr.GetStaffProfile(db, tenantA, linked.ID)
	if got.TenantID != tenantA || got.FullName != "Renamed" || got.ContractEndDate == nil {
		t.Fatalf("after patch: tenant %q name %q end %v", got.TenantID, got.FullName, got.ContractEndDate)
	}
	rec = call(t, db, tenantB, ub, h.UpdateStaffProfile, http.MethodPatch, `{"full_name":"B"}`, "id", linked.ID.String())
	if rec.Code != http.StatusNotFound {
		t.Fatalf("tenant B patching tenant A's profile: %d, want 404", rec.Code)
	}
	rec = call(t, db, tenantA, ua, h.CreateStaffProfile, http.MethodPost, `{"tenant_id":"tenant-b","full_name":"Via API","email":"api@example.com","national_id":"N-9","employment_number":"E-9"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create over HTTP: %d %s", rec.Code, rec.Body.String())
	}
	var created struct {
		Data models.StaffProfile `json:"data"`
	}
	json.Unmarshal(rec.Body.Bytes(), &created)
	if created.Data.TenantID != tenantA {
		t.Fatalf("created over HTTP in tenant %q, want %q", created.Data.TenantID, tenantA)
	}
}

func TestLeaveApproveAndRejectFlow(t *testing.T) {
	db := newDB(t)
	worker := testdb.User(t, db, tenantA, "user")
	peer := testdb.User(t, db, tenantA, "user")
	boss := testdb.User(t, db, tenantA, "admin")
	outsider := testdb.User(t, db, tenantB, "admin")
	day := func(s string) time.Time { d, _ := time.Parse("2006-01-02", s); return d }

	mk := func(a hr.Actor) *models.LeaveRequest {
		t.Helper()
		r, err := hr.CreateLeaveRequest(scoped(db, a.TenantID), a, hr.LeaveInput{LeaveType: "annual", StartDate: day("2026-12-14"), EndDate: day("2026-12-15")})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	_, err := hr.CreateLeaveRequest(db, staff(worker), hr.LeaveInput{LeaveType: "annual", StartDate: day("2026-12-15"), EndDate: day("2026-12-14")})
	wantErr(t, err, hr.ErrInvalid, "end before start")
	_, err = hr.CreateLeaveRequest(db, staff(worker), hr.LeaveInput{StartDate: day("2026-12-15"), EndDate: day("2026-12-16")})
	wantErr(t, err, hr.ErrInvalid, "no leave type")

	first, second, third := mk(staff(worker)), mk(staff(worker)), mk(staff(worker))
	mk(staff(peer))

	// staff see their own requests, managers see all of the tenant, other tenants none
	if l, _ := hr.ListLeaveRequests(db, staff(worker), hr.LeaveFilter{}); len(l) != 3 {
		t.Fatalf("staff sees %d requests, want their 3", len(l))
	}
	if l, _ := hr.ListLeaveRequests(db, manager(boss), hr.LeaveFilter{}); len(l) != 4 {
		t.Fatalf("manager sees %d requests, want 4", len(l))
	}
	if l, _ := hr.ListLeaveRequests(db, manager(outsider), hr.LeaveFilter{}); len(l) != 0 {
		t.Fatalf("another tenant sees %d requests", len(l))
	}
	_, err = hr.GetLeaveRequest(db, staff(peer), first.ID)
	wantErr(t, err, hr.ErrNotFound, "staff reading a colleague's request")
	_, err = hr.GetLeaveRequest(db, manager(outsider), first.ID)
	wantErr(t, err, hr.ErrNotFound, "another tenant reading a request")

	wantErr(t, hr.ApproveLeaveRequest(db, staff(worker), first.ID, ""), hr.ErrForbidden, "approving without hr.leave.manage")
	wantErr(t, hr.ApproveLeaveRequest(db, manager(outsider), first.ID, ""), hr.ErrNotFound, "another tenant approving")
	if err := hr.ApproveLeaveRequest(db, manager(boss), first.ID, " enjoy "); err != nil {
		t.Fatal(err)
	}
	got, _ := hr.GetLeaveRequest(db, manager(boss), first.ID)
	if got.Status != models.LeaveStatusApproved || got.ApprovedByID == nil || *got.ApprovedByID != boss.ID || got.ApprovedAt == nil || got.ApproverComments != "enjoy" {
		t.Fatalf("approved request: %+v", got)
	}
	wantErr(t, hr.ApproveLeaveRequest(db, manager(boss), first.ID, ""), hr.ErrInvalid, "approving twice")
	wantErr(t, hr.RejectLeaveRequest(db, manager(boss), first.ID, ""), hr.ErrInvalid, "rejecting an approved request")

	if err := hr.RejectLeaveRequest(db, manager(boss), second.ID, "busy month"); err != nil {
		t.Fatal(err)
	}
	got, _ = hr.GetLeaveRequest(db, staff(worker), second.ID)
	if got.Status != models.LeaveStatusRejected || got.ApproverComments != "busy month" {
		t.Fatalf("rejected request: %+v", got)
	}

	wantErr(t, hr.CancelLeaveRequest(db, staff(peer), third.ID), hr.ErrForbidden, "cancelling a colleague's request")
	wantErr(t, hr.CancelLeaveRequest(db, staff(worker), first.ID), hr.ErrInvalid, "cancelling an approved request")
	if err := hr.CancelLeaveRequest(db, staff(worker), third.ID); err != nil {
		t.Fatal(err)
	}
	if l, _ := hr.ListLeaveRequests(db, staff(worker), hr.LeaveFilter{Status: "cancelled"}); len(l) != 1 || l[0].ID != third.ID {
		t.Fatalf("cancelled filter: %d", len(l))
	}

	// over HTTP: a manager approves, a 404 for a request of another tenant
	h := hr.NewHandler()
	fourth := mk(staff(worker))
	rec := call(t, db, tenantA, peer, h.RejectLeaveRequest, http.MethodPost, `{"comments":"no"}`, "id", fourth.ID.String())
	if rec.Code != http.StatusForbidden {
		t.Fatalf("staff without hr.leave.manage rejecting over HTTP: %d %s", rec.Code, rec.Body.String())
	}
	root := testdb.User(t, db, tenantB, "super_admin") // holds every permission in tenant B
	rec = call(t, db, tenantB, root, h.RejectLeaveRequest, http.MethodPost, `{"comments":"no"}`, "id", fourth.ID.String())
	if rec.Code != http.StatusNotFound {
		t.Fatalf("other tenant rejecting over HTTP: %d %s", rec.Code, rec.Body.String())
	}
	rec = call(t, db, tenantA, boss, h.ApproveLeaveRequest, http.MethodPost, ``, "id", fourth.ID.String())
	if rec.Code != http.StatusForbidden {
		t.Fatalf("admin role without the permission row approving: %d", rec.Code)
	}
	bossRoot := testdb.User(t, db, tenantA, "super_admin")
	rec = call(t, db, tenantA, bossRoot, h.ApproveLeaveRequest, http.MethodPost, ``, "id", fourth.ID.String())
	if rec.Code != http.StatusOK {
		t.Fatalf("approving over HTTP with an empty body: %d %s", rec.Code, rec.Body.String())
	}

	a, err := hr.GetAnalytics(scoped(db, tenantA), tenantA)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int64{}
	for _, s := range a.LeaveByStatus {
		counts[s.Status] = s.Count
	}
	if counts["approved"] != 2 || counts["rejected"] != 1 || counts["cancelled"] != 1 || counts["pending"] != 1 {
		t.Fatalf("analytics by status: %v", counts)
	}
	if b, _ := hr.GetAnalytics(db, tenantB); len(b.LeaveByStatus) != 0 {
		t.Fatalf("tenant B analytics count tenant A's leave: %v", b.LeaveByStatus)
	}
}

func TestApplicationsAreTenantScoped(t *testing.T) {
	db := newDB(t)
	boss := testdb.User(t, db, tenantA, "admin")
	testdb.User(t, db, tenantA, "user") // the "user" role exists in tenant A
	outsider := testdb.User(t, db, tenantB, "admin")
	dept := models.Department{Name: "Registry", Code: "REG", TenantID: tenantA}
	db.Create(&dept)

	in := hr.ApplicationInput{FirstName: "Mutale", LastName: "Banda", Email: "mutale@example.com", DepartmentID: &dept.ID, Position: "Clerk"}
	app, err := hr.SubmitApplication(scoped(db, tenantA), tenantA, in)
	if err != nil {
		t.Fatal(err)
	}
	_, err = hr.SubmitApplication(db, tenantA, in)
	wantErr(t, err, hr.ErrConflict, "a second pending application")
	bad := in
	bad.Email, bad.DepartmentID = "other@example.com", &uuid.UUID{1}
	_, err = hr.SubmitApplication(db, tenantA, bad)
	wantErr(t, err, hr.ErrInvalid, "a department of no tenant")

	if l, _ := hr.ListApplications(scoped(db, tenantA), tenantA, "pending"); len(l) != 1 || l[0].Department == nil {
		t.Fatalf("tenant A lists %d applications", len(l))
	}
	if l, _ := hr.ListApplications(scoped(db, tenantB), tenantB, ""); len(l) != 0 {
		t.Fatalf("tenant B sees %d of tenant A's applications", len(l))
	}
	_, err = hr.GetApplication(db, tenantB, app.ID)
	wantErr(t, err, hr.ErrNotFound, "tenant B reading an application")
	_, err = hr.ApproveApplication(db, staff(outsider), app.ID, hr.ApprovalInput{TempPassword: "Temp-pass-1"})
	wantErr(t, err, hr.ErrNotFound, "tenant B approving")
	wantErr(t, hr.RejectApplication(db, staff(outsider), app.ID, ""), hr.ErrNotFound, "tenant B rejecting")
	_, err = hr.ApproveApplication(db, staff(boss), app.ID, hr.ApprovalInput{TempPassword: "Temp-pass-1", RoleSlug: "no-such-role"})
	wantErr(t, err, hr.ErrInvalid, "an unknown role")

	// an offline profile with the applicant's email is linked, not duplicated
	offline, err := hr.CreateStaffProfile(db, tenantA, hr.StaffProfileInput{FullName: "M. Banda", Email: "mutale@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	res, err := hr.ApproveApplication(scoped(db, tenantA), staff(boss), app.ID, hr.ApprovalInput{TempPassword: "Temp-pass-1"})
	if err != nil {
		t.Fatal(err)
	}
	if res.User.TenantID != tenantA || res.User.RoleSlug != "user" || res.TempPassword != "Temp-pass-1" || res.User.PasswordHash != "" {
		t.Fatalf("approved user: tenant %q role %q", res.User.TenantID, res.User.RoleSlug)
	}
	if res.StaffProfile.ID != offline.ID || res.StaffProfile.TenantID != tenantA || res.StaffProfile.UserID == nil || *res.StaffProfile.UserID != res.User.ID {
		t.Fatalf("approval must link the offline profile in the tenant: %+v", res.StaffProfile)
	}
	var stored models.User
	db.First(&stored, "id = ?", res.User.ID)
	if stored.TenantID != tenantA || stored.PasswordHash == "" {
		t.Fatalf("stored user in tenant %q", stored.TenantID)
	}
	got, _ := hr.GetApplication(db, tenantA, app.ID)
	if got.Status != models.ApplicationStatusApproved || got.ReviewedByID == nil || *got.ReviewedByID != boss.ID {
		t.Fatalf("application after approval: %+v", got)
	}
	_, err = hr.ApproveApplication(db, staff(boss), app.ID, hr.ApprovalInput{TempPassword: "x"})
	wantErr(t, err, hr.ErrInvalid, "approving twice")

	second, err := hr.SubmitApplication(db, tenantA, hr.ApplicationInput{FirstName: "Chola", LastName: "Phiri", Email: "chola@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if err := hr.RejectApplication(db, staff(boss), second.ID, "no vacancy"); err != nil {
		t.Fatal(err)
	}
	got, _ = hr.GetApplication(db, tenantA, second.ID)
	if got.Status != models.ApplicationStatusRejected || got.ReviewerNotes != "no vacancy" {
		t.Fatalf("rejected application: %+v", got)
	}

	// user search only finds users of the caller's tenant
	found, err := hr.SearchUsers(scoped(db, tenantA), tenantA, "mutale")
	if err != nil || len(found) != 1 {
		t.Fatalf("search in tenant A: %d %v", len(found), err)
	}
	if found, _ := hr.SearchUsers(db, tenantB, "mutale"); len(found) != 0 {
		t.Fatalf("tenant B finds tenant A's user")
	}
	if found, _ := hr.SearchUsers(db, tenantA, "m"); len(found) != 0 {
		t.Fatalf("one character searches nothing")
	}
}
