package services_test

import (
	"testing"

	"backend/db"
	"backend/internal/testdb"
	"backend/modules/captures"
	"backend/modules/profiles"
	config "backend/pkg"
	"backend/services"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

// OnboardTenant on the production-migrated schema must create the tenant's RBAC
// including the ProfileIQ and CaptureIQ permissions.
func TestOnboardTenantOnProductionMigratedSchema(t *testing.T) {
	gdb := testdb.OpenProduction(t)
	log := zap.NewNop().Sugar()
	if err := db.MigrateDB(gdb, log); err != nil {
		t.Fatal(err)
	}
	if err := profiles.Migrate(gdb, log); err != nil {
		t.Fatal(err)
	}
	if err := captures.Migrate(gdb); err != nil {
		t.Fatal(err)
	}
	defer db.UseConnectionForTest(gdb)()

	tenant := uuid.NewString()
	svc := services.NewTenantService(&config.Config{}, log)
	if err := svc.OnboardTenant("Onboard Co", tenant, "company", "", "", "", "", "", ""); err != nil {
		t.Fatalf("OnboardTenant: %v", err)
	}
	// ONB6: direct provisioning by the platform admin is immediately ACTIVE
	var state, status string
	gdb.Raw("SELECT state FROM onboarding_requests WHERE tenant_id = ?", tenant).Scan(&state)
	gdb.Raw("SELECT status FROM tenants WHERE id::text = ?", tenant).Scan(&status)
	if state != "ACTIVE" || status != "active" {
		t.Errorf("direct provisioning must be ACTIVE, got %s / %s", state, status)
	}
	for _, code := range []string{"profiles.view", "profiles.manage", "capture.create", "capture.review"} {
		var n int64
		gdb.Raw(`SELECT COUNT(*) FROM role_permissions rp JOIN roles r ON r.id = rp.role_id JOIN permissions p ON p.id = rp.permission_id
			WHERE r.tenant_id = ? AND r.slug = 'user' AND p.code = ?`, tenant, code).Scan(&n)
		if n != 1 {
			t.Errorf("user role should have %s once, has %d", code, n)
		}
	}
}
