package maker_checker_test

import (
	"testing"

	appdb "backend/db"
	"backend/internal/testdb"
	"backend/models"
	mc "backend/modules/maker_checker"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

// The module migration runs after the core migration in production. It must be
// idempotent there, give old approvals their request's tenant, and leave a
// schema the module works on.
func TestMigrationsOnProductionSchema(t *testing.T) {
	gdb := testdb.OpenProduction(t)
	if err := appdb.MigrateDB(gdb, zap.NewNop().Sugar()); err != nil {
		t.Fatalf("MigrateDB: %v", err)
	}

	tenant := uuid.NewString()
	maker := models.User{TenantID: tenant, Email: "maker@example.com", PasswordHash: "x", RoleSlug: "admin", FirstName: "M"}
	checker := models.User{TenantID: tenant, Email: "checker@example.com", PasswordHash: "x", RoleSlug: "admin", FirstName: "C"}
	for _, u := range []*models.User{&maker, &checker} {
		if err := gdb.Create(u).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := gdb.Create(&models.Role{TenantID: tenant, Slug: "admin", Name: "Admin", IsSystem: true}).Error; err != nil {
		t.Fatal(err)
	}
	// an approval written before creates were stamped with the tenant
	old := models.MakerCheckerRequest{TenantID: tenant, ActionCode: "user.delete", InitiatorUserID: maker.ID, Status: models.MCRequestPending, RequestData: "{}"}
	if err := gdb.Create(&old).Error; err != nil {
		t.Fatal(err)
	}
	if err := gdb.Exec(`INSERT INTO maker_checker_approvals (id, tenant_id, request_id, approver_user_id, approved, created_at, updated_at)
		VALUES (?, '', ?, ?, true, now(), now())`, uuid.New(), old.ID, checker.ID).Error; err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 2; i++ {
		if err := mc.Migrate(gdb); err != nil {
			t.Fatalf("maker_checker.Migrate run %d: %v", i+1, err)
		}
	}
	var empty int64
	gdb.Model(&models.MakerCheckerApproval{}).Where("tenant_id = ''").Count(&empty)
	if empty != 0 {
		t.Fatalf("%d approvals still have no tenant", empty)
	}
	var unique int64
	gdb.Raw(`SELECT COUNT(*) FROM pg_indexes WHERE indexname IN ('ux_mc_approvals_request_approver', 'idx_mc_rules_tenant_action') AND indexdef LIKE '%UNIQUE%WHERE%'`).Scan(&unique)
	if unique != 2 {
		t.Fatalf("%d of the 2 partial unique indexes exist", unique)
	}

	r, err := mc.CreateRule(gdb, tenant, mc.RuleInput{Name: "Delete users", ActionCode: "user.delete", RequiredApprovals: 1, ApproverSlug: "admin"})
	if err != nil {
		t.Fatal(err)
	}
	// the old approval counts: the old request is a duplicate answer for checker
	if _, err := mc.ApproveRequest(gdb, mc.Actor{TenantID: tenant, UserID: checker.ID}, old.ID, ""); err == nil {
		t.Fatalf("a second answer from the same checker on the old request was accepted")
	}
	req, err := mc.CreateRequest(gdb, mc.Actor{TenantID: tenant, UserID: maker.ID}, mc.RequestInput{ActionCode: "user.delete"})
	if err != nil {
		t.Fatal(err)
	}
	if status, err := mc.ApproveRequest(gdb, mc.Actor{TenantID: tenant, UserID: checker.ID}, req.ID, ""); err != nil || status != models.MCRequestApproved {
		t.Fatalf("approve: %v %v", status, err)
	}
	if err := mc.DeleteRule(gdb, tenant, r.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := mc.CreateRule(gdb, tenant, mc.RuleInput{Name: "Again", ActionCode: "user.delete", RequiredApprovals: 1, ApproverSlug: "admin"}); err != nil {
		t.Fatalf("a rule for the action of a deleted rule: %v", err)
	}
}
