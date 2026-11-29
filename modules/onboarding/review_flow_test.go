package onboarding_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"time"
	"testing"

	"backend/db"
	"backend/global"
	"backend/internal/testdb"
	"backend/middleware"
	"backend/models"
	"backend/modules/auth"
	"backend/modules/onboarding"
	config "backend/pkg"
	"backend/services"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"go.uber.org/zap"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

type flow struct {
	t   *testing.T
	db  *gorm.DB
	svc onboarding.Service
	h   onboarding.Handler
}

func newFlow(t *testing.T) *flow {
	t.Helper()
	// the SQL migrations are found relative to the repository root
	wd, _ := os.Getwd()
	if err := os.Chdir("../.."); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(wd) })
	gdb := testdb.OpenProduction(t)
	log := zap.NewNop().Sugar()
	if err := db.MigrateDB(gdb, log); err != nil {
		t.Fatalf("MigrateDB: %v", err)
	}
	t.Cleanup(db.UseConnectionForTest(gdb))
	cfg := &config.Config{}
	app := global.New(cfg, log, services.NewEmailService(cfg), nil)
	svc := onboarding.NewService(app)
	return &flow{t: t, db: gdb, svc: svc, h: onboarding.NewHandler(svc)}
}

// initiate creates a company through the ControlHub service call and returns its tenant id and setup token.
func (f *flow) initiate(name, email string) (tenant, token string, reqID uuid.UUID) {
	f.t.Helper()
	resp, err := f.svc.InitiateOnboarding(f.db, name, email)
	if err != nil {
		f.t.Fatal(err)
	}
	var inv models.OnboardingInvitation
	if err := f.db.Where("tenant_id = ?", resp.TenantID).First(&inv).Error; err != nil {
		f.t.Fatal(err)
	}
	var req models.OnboardingRequest
	f.db.Where("tenant_id = ?", resp.TenantID).First(&req)
	return resp.TenantID, inv.Token, req.ID
}

// claim posts to the real public claim handler.
func (f *flow) claim(token, password string) (int, string) {
	f.t.Helper()
	e := echo.New()
	body := `{"token":"` + token + `","password":"` + password + `","first_name":"Ada","last_name":"Admin"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/onboarding/invitations/claim", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	if err := f.h.ClaimInvitation(e.NewContext(req, rec)); err != nil {
		f.t.Fatal(err)
	}
	return rec.Code, rec.Body.String()
}

func (f *flow) request(tenant string) models.OnboardingRequest {
	var r models.OnboardingRequest
	if err := f.db.Where("tenant_id = ?", tenant).First(&r).Error; err != nil {
		f.t.Fatal(err)
	}
	return r
}

func (f *flow) tenantStatus(tenant string) string {
	var s string
	f.db.Raw("SELECT status FROM tenants WHERE id::text = ?", tenant).Scan(&s)
	return s
}

func (f *flow) adminUser(tenant, email string) models.User {
	var u models.User
	if err := f.db.Where("tenant_id = ? AND email = ?", tenant, email).First(&u).Error; err != nil {
		f.t.Fatalf("user %s: %v", email, err)
	}
	return u
}

func completeDetails(email string) onboarding.SubmitRequest {
	return onboarding.SubmitRequest{
		CompanyName: "Acme Ltd", CompanyType: "enterprise", RegistrationNumber: "R-1", Location: "Plot 1", District: "Lusaka",
		Province: "Lusaka", ContactEmail: email, ContactPhone: "0977000000", CommercialLead: "Ada Admin",
	}
}

func (f *flow) addVerifiedDoc(tenant string, reqID uuid.UUID) {
	f.t.Helper()
	d := models.OnboardingDocument{OnboardingRequestID: reqID, TenantID: tenant, DocumentType: "other", FilePath: "x", FileHash: "h", FileSize: 1, VerificationStatus: "VERIFIED"}
	if err := f.db.Create(&d).Error; err != nil {
		f.t.Fatal(err)
	}
}

// ONB1: claiming sets up the login but does not activate an unapproved company.
func TestClaimDoesNotActivateUnapprovedCompany(t *testing.T) {
	f := newFlow(t)
	tenant, token, _ := f.initiate("Claim Co", "owner@claim.example")
	if code, body := f.claim(token, "short"); code == 200 {
		t.Fatalf("a short password must be refused: %s", body)
	}
	if code, body := f.claim(token, "a-good-password"); code != 200 {
		t.Fatalf("claim: %d %s", code, body)
	}
	if st := f.request(tenant).State; st != "REGISTERED" {
		t.Errorf("request must stay REGISTERED, is %s", st)
	}
	if st := f.tenantStatus(tenant); st != "inactive" {
		t.Errorf("tenant must stay inactive, is %s", st)
	}
	u := f.adminUser(tenant, "owner@claim.example")
	if !u.IsActive || u.RoleSlug != "super_admin" || bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte("a-good-password")) != nil {
		t.Errorf("the admin login must be set up: %+v", u)
	}
	// repeated claim is idempotent and never resets the password
	hash := u.PasswordHash
	if code, _ := f.claim(token, "another-password-1"); code != 200 {
		t.Errorf("a repeated claim must succeed, got %d", code)
	}
	if f.adminUser(tenant, "owner@claim.example").PasswordHash != hash {
		t.Error("a repeated claim reset the password")
	}
	// the platform stays closed to this tenant, the onboarding routes stay open
	gate := middleware.OnboardingGate()
	call := func(path string) int {
		e := echo.New()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)
		c.Set("tenant_id", tenant)
		_ = gate(func(c echo.Context) error { return c.NoContent(http.StatusOK) })(c)
		return rec.Code
	}
	if call("/api/v1/accounts") != http.StatusForbidden {
		t.Error("the platform must be closed until approval")
	}
	if call("/api/v1/onboarding/status") != http.StatusOK || call("/api/v1/auth/login") != http.StatusOK {
		t.Error("login and the onboarding wizard must stay reachable")
	}
}

// ONB1: concurrent claims set up one login.
func TestConcurrentClaimsSetUpOneLogin(t *testing.T) {
	f := newFlow(t)
	tenant, token, _ := f.initiate("Race Co", "owner@race.example")
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); f.claim(token, "a-good-password") }()
	}
	wg.Wait()
	var n int64
	f.db.Model(&models.User{}).Where("tenant_id = ?", tenant).Count(&n)
	if n != 1 {
		t.Errorf("%d users created, want 1", n)
	}
}

// ONB1: suspended or deactivated companies cannot be claimed.
func TestClaimRefusedForSuspendedOrDeactivated(t *testing.T) {
	f := newFlow(t)
	for _, state := range []string{"SUSPENDED", "DEACTIVATED"} {
		tenant, token, _ := f.initiate("Gone "+state, state+"@x.example")
		f.db.Model(&models.OnboardingRequest{}).Where("tenant_id = ?", tenant).Update("state", state)
		if code, _ := f.claim(token, "a-good-password"); code == 200 {
			t.Errorf("%s: claim must be refused", state)
		}
		var n int64
		f.db.Model(&models.User{}).Where("tenant_id = ?", tenant).Count(&n)
		if n != 0 || f.request(tenant).State != state {
			t.Errorf("%s: nothing may change (users=%d state=%s)", state, n, f.request(tenant).State)
		}
	}
}

// ONB2: approval activates through the claimed admin even when the contact email was edited, and
// never promotes an unrelated user who has the contact email.
func TestApprovalActivatesClaimedAdminNotEmailLookalike(t *testing.T) {
	f := newFlow(t)
	tenant, token, reqID := f.initiate("Appr Co", "owner@appr.example")
	if code, body := f.claim(token, "a-good-password"); code != 200 {
		t.Fatal(body)
	}
	// someone else in the tenant has the email the contact will be changed to
	other := models.User{Email: "lookalike@appr.example", PasswordHash: "x", RoleSlug: "user", AccountType: models.AccountTypeAdmin, IsActive: true, IsVerified: true}
	other.TenantID = tenant
	if err := f.db.Create(&other).Error; err != nil {
		t.Fatal(err)
	}
	// ONB3: an incomplete submission is refused, drafts may be incomplete
	if _, err := f.svc.UpdateDraft(f.db, tenant, onboarding.SubmitRequest{CompanyName: "Appr Co"}); err != nil {
		t.Fatalf("drafts may be incomplete: %v", err)
	}
	if _, err := f.svc.Submit(f.db, tenant, onboarding.SubmitRequest{CompanyName: "Appr Co"}); err == nil {
		t.Fatal("an incomplete submission must be refused")
	}
	bad := completeDetails("not-an-email")
	if _, err := f.svc.Submit(f.db, tenant, bad); err == nil {
		t.Fatal("an invalid contact email must be refused")
	}
	// a document of another request does not count
	f.addVerifiedDoc(tenant, uuid.New())
	if _, err := f.svc.Submit(f.db, tenant, completeDetails("lookalike@appr.example")); err == nil {
		t.Fatal("documents of another request must not count")
	}
	f.addVerifiedDoc(tenant, reqID)
	if _, err := f.svc.Submit(f.db, tenant, completeDetails("lookalike@appr.example")); err != nil {
		t.Fatalf("complete submission: %v", err)
	}
	if st := f.request(tenant).State; st != "SUBMITTED" {
		t.Fatalf("state %s", st)
	}
	if st := f.tenantStatus(tenant); st != "inactive" {
		t.Fatalf("still inactive before approval, is %s", st)
	}
	if _, err := f.svc.AdminTransition(f.db, reqID.String(), uuid.NewString(), onboarding.AdminTransitionRequest{State: "APPROVED"}); err != nil {
		t.Fatal(err)
	}
	if st := f.request(tenant).State; st != "ACTIVE" {
		t.Errorf("approval with a claimed admin must activate, state %s", st)
	}
	if f.tenantStatus(tenant) != "active" {
		t.Error("tenant must be active after approval")
	}
	if f.adminUser(tenant, "lookalike@appr.example").RoleSlug != "user" {
		t.Error("an unrelated user with the contact email was promoted")
	}
	if f.adminUser(tenant, "owner@appr.example").RoleSlug != "super_admin" {
		t.Error("the claimed admin must remain super_admin")
	}
}

// ONB1/ONB2: claiming after approval activates; each state keeps its state on claim.
func TestClaimAfterApprovalActivatesAndOtherStatesKeepTheirs(t *testing.T) {
	f := newFlow(t)
	for _, state := range []string{"SUBMITTED", "UNDER_REVIEW", "INFO_REQUESTED", "REJECTED"} {
		tenant, token, _ := f.initiate("Keep "+state, state+"@keep.example")
		f.db.Model(&models.OnboardingRequest{}).Where("tenant_id = ?", tenant).Update("state", state)
		if code, body := f.claim(token, "a-good-password"); code != 200 {
			t.Fatalf("%s: %s", state, body)
		}
		if got := f.request(tenant).State; got != state {
			t.Errorf("%s claim changed state to %s", state, got)
		}
	}
	tenant, token, reqID := f.initiate("Approved First", "first@x.example")
	f.addVerifiedDoc(tenant, reqID)
	f.db.Model(&models.OnboardingRequest{}).Where("tenant_id = ?", tenant).Update("state", "SUBMITTED")
	if _, err := f.svc.AdminTransition(f.db, reqID.String(), uuid.NewString(), onboarding.AdminTransitionRequest{State: "APPROVED"}); err != nil {
		t.Fatal(err)
	}
	if st := f.request(tenant).State; st != "APPROVED" {
		t.Fatalf("with nobody claimed yet the company waits at APPROVED, is %s", st)
	}
	var inv models.OnboardingInvitation
	f.db.Where("tenant_id = ? AND status IN ?", tenant, []string{"PENDING_SIGNUP", "INVITED"}).Order("created_at DESC").First(&inv)
	if code, body := f.claim(inv.Token, "a-good-password"); code != 200 {
		t.Fatal(body)
	}
	if st := f.request(tenant).State; st != "ACTIVE" || f.tenantStatus(tenant) != "active" {
		t.Errorf("claim after approval activates: %s / %s", st, f.tenantStatus(tenant))
	}
	_ = token
}

// ONB4: resend for unclaimed REGISTERED; refused for DEACTIVATED/SUSPENDED; reviewers can list unclaimed.
func TestResendAndUnclaimedList(t *testing.T) {
	f := newFlow(t)
	tenant, token, reqID := f.initiate("Resend Co", "owner@resend.example")
	list, total, err := f.svc.AdminList(f.db, "", "unclaimed", 1, 50)
	if err != nil || total != 1 || len(list) != 1 {
		t.Fatalf("unclaimed list: %v %d", err, total)
	}
	if err := f.svc.AdminResendInvitation(f.db, reqID.String(), uuid.NewString(), onboarding.ResendInvitationRequest{}); err != nil {
		t.Fatalf("resend for unclaimed REGISTERED: %v", err)
	}
	var invs []models.OnboardingInvitation
	f.db.Where("tenant_id = ? AND status = ?", tenant, "PENDING_SIGNUP").Find(&invs)
	if len(invs) != 1 || invs[0].Token == token {
		t.Fatalf("one fresh pending invitation expected, got %d", len(invs))
	}
	if code, body := f.claim(invs[0].Token, "a-good-password"); code != 200 {
		t.Fatal(body)
	}
	if _, total, _ := f.svc.AdminList(f.db, "", "unclaimed", 1, 50); total != 0 {
		t.Error("a claimed company leaves the unclaimed list")
	}
	if err := f.svc.AdminResendInvitation(f.db, reqID.String(), uuid.NewString(), onboarding.ResendInvitationRequest{}); err == nil {
		t.Error("resend after a claim must be refused")
	}
	for _, state := range []string{"DEACTIVATED", "SUSPENDED"} {
		_, _, rid := f.initiate("Dead "+state, state+"@dead.example")
		f.db.Model(&models.OnboardingRequest{}).Where("id = ?", rid).Update("state", state)
		if err := f.svc.AdminResendInvitation(f.db, rid.String(), uuid.NewString(), onboarding.ResendInvitationRequest{}); err == nil {
			t.Errorf("resend must be refused for %s", state)
		}
	}
}

// call runs a client onboarding handler as the given user of the tenant.
func (f *flow) asUser(tenant string, u models.User, h func(echo.Context) error, method, body string) (int, string) {
	f.t.Helper()
	e := echo.New()
	req := httptest.NewRequest(method, "/api/v1/onboarding/x", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)
	c.Set("tenantID", tenant)
	c.Set("tenant_id", tenant)
	c.Set("db", f.db.Where("tenant_id = ?", tenant).Session(&gorm.Session{NewDB: false}))
	c.Set("user_id", u.ID.String())
	c.Set("user", &u)
	if err := h(c); err != nil {
		f.t.Fatal(err)
	}
	return rec.Code, rec.Body.String()
}

// N6: only the tenant's admin may edit, submit, upload or read the onboarding; the approval
// invitation goes to the address it was first sent to; public registration cannot join a tenant that is not active.
func TestOnlyTheTenantAdminCanDriveOnboardingAndApprovalMailsTheOriginalAddress(t *testing.T) {
	f := newFlow(t)
	tenant, token, reqID := f.initiate("Takeover Co", "owner@takeover.example")
	if code, body := f.claim(token, "a-good-password"); code != 200 {
		t.Fatal(body)
	}
	t.Logf("state after claim: %s", f.request(tenant).State)
	admin := f.adminUser(tenant, "owner@takeover.example")
	intruder := models.User{Email: "intruder@takeover.example", PasswordHash: "x", RoleSlug: "user", AccountType: models.AccountTypeStaff, IsActive: true, IsVerified: true}
	intruder.TenantID = tenant
	if err := f.db.Create(&intruder).Error; err != nil {
		t.Fatal(err)
	}
	evil := `{"company_name":"Takeover Co","company_type":"enterprise","registration_number":"R","location":"x","district":"x","province":"x","contact_email":"attacker@evil.example","contact_phone":"1","commercial_lead":"x"}`
	for name, h := range map[string]func(echo.Context) error{"draft": f.h.UpdateDraft, "submit": f.h.Submit, "status": f.h.GetStatus, "timeline": f.h.GetTimeline} {
		method := "PUT"
		if name == "status" || name == "timeline" {
			method = "GET"
		}
		if code, _ := f.asUser(tenant, intruder, h, method, evil); code != http.StatusForbidden {
			t.Errorf("%s by an ordinary user must be 403, got %d", name, code)
		}
	}
	if got := f.request(tenant).ContactEmail; got != "owner@takeover.example" {
		t.Errorf("the contact email was changed by an ordinary user: %s", got)
	}
	// the admin may, and may even change the contact email, but approval still mails the original invite address
	if code, body := f.asUser(tenant, admin, f.h.UpdateDraft, "PUT", evil); code != http.StatusOK {
		t.Fatalf("the admin's draft: %d %s", code, body)
	}
	f.db.Model(&models.OnboardingRequest{}).Where("tenant_id = ?", tenant).Update("state", "SUBMITTED")
	f.addVerifiedDoc(tenant, reqID)
	f.db.Model(&models.OnboardingInvitation{}).Where("tenant_id = ?", tenant).Update("claimed_user_id", nil).Update("status", "EXPIRED")
	if _, err := f.svc.AdminTransition(f.db, reqID.String(), uuid.NewString(), onboarding.AdminTransitionRequest{State: "APPROVED"}); err != nil {
		t.Fatal(err)
	}
	var inv models.OnboardingInvitation
	f.db.Where("tenant_id = ? AND status = ?", tenant, "PENDING_SIGNUP").First(&inv)
	if inv.Email != "owner@takeover.example" {
		t.Errorf("the approval invitation went to %q, not the original invite address", inv.Email)
	}
}

// N6: public registration cannot join a company that has not been approved.
func TestPublicRegistrationRefusedForInactiveTenant(t *testing.T) {
	f := newFlow(t)
	tenant, _, _ := f.initiate("Closed Co", "owner@closed.example")
	cfg := &config.Config{}
	svc := auth.NewService(global.New(cfg, zap.NewNop().Sugar(), services.NewEmailService(cfg), nil))
	err := svc.Register(f.db, &auth.RegisterRequest{Email: "joiner@closed.example", Password: "a-good-password", FirstName: "J", LastName: "Oiner", TenantID: tenant})
	if err == nil {
		t.Fatal("registering into a company that is not active must be refused")
	}
	var n int64
	f.db.Model(&models.User{}).Where("tenant_id = ?", tenant).Count(&n)
	if n != 0 {
		t.Errorf("%d users were created", n)
	}
}

// N10: an active company's setup link cannot be resent to a new address (a second super_admin).
func TestResendRefusedForActiveCompany(t *testing.T) {
	f := newFlow(t)
	tenant, token, reqID := f.initiate("Active Co", "owner@active.example")
	f.claim(token, "a-good-password")
	f.db.Model(&models.OnboardingRequest{}).Where("tenant_id = ?", tenant).Update("state", "ACTIVE")
	if err := f.svc.AdminResendInvitation(f.db, reqID.String(), uuid.NewString(), onboarding.ResendInvitationRequest{Email: "second@active.example"}); err == nil {
		t.Fatal("resending to another address for an active company must be refused")
	}
	var n int64
	f.db.Model(&models.OnboardingInvitation{}).Where("tenant_id = ? AND email = ?", tenant, "second@active.example").Count(&n)
	if n != 0 {
		t.Error("an invitation for another address was created")
	}
}

// N12: a transition decided on stale data must not overwrite a change made meanwhile.
func TestTransitionDoesNotOverwriteAConcurrentChange(t *testing.T) {
	f := newFlow(t)
	tenant, _, reqID := f.initiate("Race Transition Co", "owner@racetr.example")
	f.addVerifiedDoc(tenant, reqID)
	f.db.Model(&models.OnboardingRequest{}).Where("tenant_id = ?", tenant).Update("state", "SUBMITTED")
	tx := f.db.Begin()
	if err := tx.Exec("SELECT 1 FROM onboarding_requests WHERE id = ? FOR UPDATE", reqID).Error; err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := f.svc.AdminTransition(f.db, reqID.String(), uuid.NewString(), onboarding.AdminTransitionRequest{State: "APPROVED"})
		done <- err
	}()
	time.Sleep(700 * time.Millisecond)
	tx.Exec("UPDATE onboarding_requests SET state = 'REJECTED' WHERE id = ?", reqID)
	tx.Commit()
	<-done
	if st := f.request(tenant).State; st != "REJECTED" {
		t.Errorf("the transition overwrote the concurrent change: state is %s", st)
	}
}

// N13: an expired link is recorded as expired even though the claim fails.
func TestExpiredClaimIsRecordedAsExpired(t *testing.T) {
	f := newFlow(t)
	tenant, token, _ := f.initiate("Expired Co", "owner@expired.example")
	f.db.Model(&models.OnboardingInvitation{}).Where("tenant_id = ?", tenant).Update("expires_at", time.Now().Add(-time.Hour))
	if code, _ := f.claim(token, "a-good-password"); code == 200 {
		t.Fatal("an expired link must not be claimable")
	}
	var inv models.OnboardingInvitation
	f.db.Where("tenant_id = ?", tenant).First(&inv)
	if inv.Status != "EXPIRED" {
		t.Errorf("status %s, want EXPIRED", inv.Status)
	}
}

// N14: re-enabling after a suspension restores only the users that suspension disabled.
func TestReactivationRestoresOnlyUsersTheSuspensionDisabled(t *testing.T) {
	f := newFlow(t)
	tenant, token, reqID := f.initiate("Suspend Co", "owner@suspend.example")
	f.claim(token, "a-good-password")
	f.db.Model(&models.OnboardingRequest{}).Where("tenant_id = ?", tenant).Update("state", "ACTIVE")
	mk := func(email string, active bool) {
		u := models.User{Email: email, PasswordHash: "x", RoleSlug: "user", AccountType: models.AccountTypeStaff, IsActive: true, IsVerified: true}
		u.TenantID = tenant
		if err := f.db.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
		if !active {
			f.db.Model(&models.User{}).Where("id = ?", u.ID).Update("is_active", false)
		}
	}
	mk("active@suspend.example", true)
	mk("fired@suspend.example", false) // deliberately disabled by an admin long before
	adminID := uuid.NewString()
	for _, st := range []string{"SUSPENDED", "ACTIVE"} {
		if _, err := f.svc.AdminTransition(f.db, reqID.String(), adminID, onboarding.AdminTransitionRequest{State: st, Notes: "n"}); err != nil {
			t.Fatalf("%s: %v", st, err)
		}
	}
	if !f.adminUser(tenant, "active@suspend.example").IsActive || !f.adminUser(tenant, "owner@suspend.example").IsActive {
		t.Error("users the suspension disabled must be enabled again")
	}
	if f.adminUser(tenant, "fired@suspend.example").IsActive {
		t.Error("a user disabled for another reason must stay disabled")
	}
}

// N11: an address that already has an account at another company cannot be claimed (it could never log in).
func TestClaimRefusedWhenTheEmailBelongsToAnotherCompany(t *testing.T) {
	f := newFlow(t)
	other, otherToken, _ := f.initiate("First Co", "shared@both.example")
	if code, body := f.claim(otherToken, "a-good-password"); code != 200 {
		t.Fatal(body)
	}
	_ = other
	second, token, _ := f.initiate("Second Co", "shared@both.example")
	if code, _ := f.claim(token, "a-good-password"); code == 200 {
		t.Fatal("claiming with an address that belongs to another company must be refused")
	}
	var n int64
	f.db.Model(&models.User{}).Where("tenant_id = ?", second).Count(&n)
	if n != 0 {
		t.Error("no user may be created")
	}
}
