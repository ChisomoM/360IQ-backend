package db_test

import (
	"testing"

	"backend/db"
	"backend/internal/testdb"
	"backend/models"
	"backend/modules/captures"
	"backend/modules/profiles"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

// The production-migrated schema has role_permissions.tenant_id as uuid. Granting
// ProfileIQ and CaptureIQ permissions, and seeding a new tenant's RBAC, must work on it.
func TestPermissionsOnProductionMigratedSchema(t *testing.T) {
	gdb := testdb.OpenProduction(t)
	log := zap.NewNop().Sugar()
	if err := db.MigrateDB(gdb, log); err != nil {
		t.Fatalf("MigrateDB: %v", err)
	}
	if err := profiles.Migrate(gdb, log); err != nil {
		t.Fatal(err)
	}
	if err := captures.Migrate(gdb); err != nil {
		t.Fatal(err)
	}
	var typ string
	gdb.Raw(`SELECT data_type FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = 'role_permissions' AND column_name = 'tenant_id'`).Scan(&typ)
	t.Logf("role_permissions.tenant_id is %s", typ)

	tenant := uuid.NewString()
	if err := gdb.Create(&models.Tenant{BaseModel: models.BaseModel{ID: uuid.MustParse(tenant)}, Name: "Prod Co", Status: "active", Type: "company", Config: "{}", Features: "{}"}).Error; err != nil {
		t.Fatalf("tenant: %v", err)
	}
	if err := db.SeedRBACRedesign(gdb, tenant, nil, log, false); err != nil {
		t.Fatalf("SeedRBACRedesign: %v", err)
	}
	for _, code := range []string{"profiles.view", "profiles.manage", "capture.create", "capture.review"} {
		var n int64
		gdb.Raw(`SELECT COUNT(*) FROM role_permissions rp JOIN roles r ON r.id = rp.role_id JOIN permissions p ON p.id = rp.permission_id
			WHERE r.tenant_id = ? AND r.slug = 'user' AND p.code = ?`, tenant, code).Scan(&n)
		if n != 1 {
			t.Errorf("user role should have %s once, has %d", code, n)
		}
	}
	// a legacy slug tenant on a uuid column: no error, nothing to insert
	if err := db.EnsureProfilePermissions(gdb, "dims"); err != nil {
		t.Errorf("legacy slug tenant: %v", err)
	}
}
