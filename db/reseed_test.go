package db_test

import (
	"testing"

	"backend/db"
	"backend/internal/testdb"
	"backend/models"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

func grantCount(g *gorm.DB, tenant, slug, code string) int64 {
	var n int64
	g.Raw(`SELECT COUNT(*) FROM role_permissions rp JOIN roles r ON r.id = rp.role_id JOIN permissions p ON p.id = rp.permission_id
		WHERE r.tenant_id = ? AND r.slug = ? AND p.code = ?`, tenant, slug, code).Scan(&n)
	return n
}

func totalGrants(g *gorm.DB, tenant string) int64 {
	var n int64
	g.Raw(`SELECT COUNT(*) FROM role_permissions WHERE tenant_id::text = ?`, tenant).Scan(&n)
	return n
}

// N2: seeding a tenant a second time (approval after InitiateOnboarding, a second dev boot) must keep
// every grant, including the ProfileIQ and CaptureIQ ones and custom ones, and an admin's revocation must stick.
func TestReseedingKeepsGrantsCustomGrantsAndRevocations(t *testing.T) {
	gdb := testdb.OpenProduction(t)
	log := zap.NewNop().Sugar()
	if err := db.MigrateDB(gdb, log); err != nil {
		t.Fatal(err)
	}
	tenant := uuid.NewString()
	if err := gdb.Create(&models.Tenant{BaseModel: models.BaseModel{ID: uuid.MustParse(tenant)}, Name: "Reseed Co", Status: "active", Type: "company", Config: "{}", Features: "{}"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.SeedRBACRedesign(gdb, tenant, nil, log, false); err != nil {
		t.Fatal(err)
	}
	for _, code := range []string{"profiles.view", "profiles.manage", "capture.create", "capture.review"} {
		if grantCount(gdb, tenant, "user", code) != 1 {
			t.Fatalf("first seed must grant %s", code)
		}
	}
	// an admin adds a custom grant and revokes one
	gdb.Exec(`INSERT INTO role_permissions (role_id, permission_id, tenant_id)
		SELECT r.id, p.id, r.tenant_id::uuid FROM roles r JOIN permissions p ON p.tenant_id = r.tenant_id
		WHERE r.tenant_id = ? AND r.slug = 'user' AND p.code = 'documents.delete'`, tenant)
	gdb.Exec(`DELETE FROM role_permissions WHERE tenant_id::text = ? AND role_id IN (SELECT id FROM roles WHERE tenant_id = ? AND slug = 'user')
		AND permission_id IN (SELECT id FROM permissions WHERE tenant_id = ? AND code = 'profiles.manage')`, tenant, tenant, tenant)
	before := totalGrants(gdb, tenant)

	for i := 0; i < 2; i++ { // approval, then another boot
		if err := db.SeedRBACRedesign(gdb, tenant, nil, log, false); err != nil {
			t.Fatal(err)
		}
	}
	for _, code := range []string{"profiles.view", "capture.create", "capture.review"} {
		if grantCount(gdb, tenant, "user", code) != 1 {
			t.Errorf("reseeding lost the grant %s", code)
		}
	}
	if grantCount(gdb, tenant, "user", "documents.delete") != 1 {
		t.Error("reseeding removed a custom grant")
	}
	if grantCount(gdb, tenant, "user", "profiles.manage") != 0 {
		t.Error("an admin's revocation was undone by reseeding")
	}
	if after := totalGrants(gdb, tenant); after != before {
		t.Errorf("grants changed from %d to %d", before, after)
	}
}
