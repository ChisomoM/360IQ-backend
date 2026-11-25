package onboarding_test

import (
	"os"
	"testing"

	"backend/db"
	"backend/global"
	"backend/internal/testdb"
	"backend/models"
	"backend/modules/onboarding"
	config "backend/pkg"
	"backend/services"

	"go.uber.org/zap"
)

// N4/N5: migrations run as one role and requests as another that cannot create tables.
// Starting a company must work, leave nothing behind when it fails, and the app role
// must not be able to rewrite the audit trail.
func TestInitiateOnboardingAsTheApplicationRole(t *testing.T) {
	wd, _ := os.Getwd()
	if err := os.Chdir("../.."); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(wd) })
	r := testdb.OpenRoles(t)
	log := zap.NewNop().Sugar()
	if err := db.MigrateDB(r.Migration, log); err != nil {
		t.Fatalf("MigrateDB as the migration role: %v", err)
	}
	// a table another role owns must not make the grant step fail
	r.Root.Exec("CREATE TABLE foreign_owned (id int)")
	if err := db.GrantAppRole(r.Migration, r.AppUser); err != nil {
		t.Fatalf("GrantAppRole must not fail on tables it does not own: %v", err)
	}
	if err := r.App.Exec("UPDATE audit_logs SET action = 'x'").Error; err == nil {
		t.Error("the app role must not be able to update the audit trail")
	}
	if err := r.App.Exec("CREATE TABLE app_made (id int)").Error; err == nil {
		t.Error("the app role must not be able to create tables")
	}

	defer db.UseConnectionForTest(r.App)()
	cfg := &config.Config{}
	app := global.New(cfg, log, services.NewEmailService(cfg), nil)
	svc := onboarding.NewService(app)
	resp, err := svc.InitiateOnboarding(r.App, "App Role Co", "owner@approle.example")
	if err != nil {
		t.Fatalf("InitiateOnboarding as the application role: %v", err)
	}
	var n int64
	r.Migration.Raw(`SELECT COUNT(*) FROM role_permissions rp JOIN roles ro ON ro.id = rp.role_id JOIN permissions p ON p.id = rp.permission_id
		WHERE ro.tenant_id = ? AND ro.slug = 'user' AND p.code IN ('profiles.view','capture.create')`, resp.TenantID).Scan(&n)
	if n != 2 {
		t.Errorf("the new tenant's user role must have the IQ grants, has %d of 2", n)
	}

	// a failure leaves no tenant behind
	r.Migration.Exec("REVOKE INSERT ON onboarding_invitations FROM " + r.AppUser)
	var before int64
	r.Migration.Model(&models.Tenant{}).Count(&before)
	if _, err := svc.InitiateOnboarding(r.App, "Fails Co", "x@fails.example"); err == nil {
		t.Fatal("this must fail")
	}
	var after int64
	r.Migration.Model(&models.Tenant{}).Count(&after)
	if after != before {
		t.Errorf("a failed initiation left %d tenant(s) behind", after-before)
	}
}
