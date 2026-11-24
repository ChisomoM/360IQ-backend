package db

import (
	"testing"

	"backend/internal/testdb"
	"backend/models"

	"gorm.io/gorm"
)

func roleHas(t *testing.T, db *gorm.DB, tenant, slug, code string) bool {
	t.Helper()
	var n int64
	err := db.Raw(`SELECT COUNT(*) FROM role_permissions rp
		JOIN roles r ON r.id = rp.role_id JOIN permissions p ON p.id = rp.permission_id
		WHERE r.tenant_id = ? AND r.slug = ? AND p.tenant_id = ? AND p.code = ? AND rp.tenant_id = ?`, tenant, slug, tenant, code, tenant).Scan(&n).Error
	if err != nil {
		t.Fatal(err)
	}
	return n > 0
}

func TestEnsureProfilePermissionsForExistingAndNewTenants(t *testing.T) {
	db := testdb.NewBase(t)
	for _, tenant := range []string{"old-tenant", "new-tenant"} {
		for _, slug := range []string{"super_admin", "admin", "user"} {
			if err := db.Create(&models.Role{TenantID: tenant, Slug: slug, Name: slug, IsSystem: true}).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	// an existing tenant already has a customised grant that must survive
	var userRole models.Role
	db.First(&userRole, "tenant_id = ? AND slug = ?", "old-tenant", "user")
	perm := models.Permission{TenantID: "old-tenant", Code: "documents.read", Description: "x"}
	db.Create(&perm)
	if err := db.Exec("INSERT INTO role_permissions (role_id, permission_id, tenant_id) VALUES (?, ?, ?)", userRole.ID, perm.ID, "old-tenant").Error; err != nil {
		t.Fatal(err)
	}

	for run := 0; run < 2; run++ { // idempotent
		if err := EnsureProfilePermissionsAllTenants(db); err != nil {
			t.Fatal(err)
		}
	}

	for _, tenant := range []string{"old-tenant", "new-tenant"} {
		for _, p := range ProfilePermissions {
			var n int64
			db.Model(&models.Permission{}).Where("tenant_id = ? AND code = ?", tenant, p.Code).Count(&n)
			if n != 1 {
				t.Fatalf("%s: permission %s exists %d times", tenant, p.Code, n)
			}
		}
		for _, code := range []string{"profiles.view", "profiles.manage", "profiles.merge", "profiles.view_sensitive"} {
			for _, slug := range []string{"super_admin", "admin"} {
				if !roleHas(t, db, tenant, slug, code) {
					t.Errorf("%s %s should have %s", tenant, slug, code)
				}
			}
		}
		for code, want := range map[string]bool{"profiles.view": true, "profiles.manage": true, "profiles.merge": false, "profiles.view_sensitive": false} {
			if got := roleHas(t, db, tenant, "user", code); got != want {
				t.Errorf("%s user %s = %v, want %v", tenant, code, got, want)
			}
		}
	}
	if !roleHas(t, db, "old-tenant", "user", "documents.read") {
		t.Error("existing grants must not be removed")
	}
	// tenants are independent
	if roleHas(t, db, "new-tenant", "user", "documents.read") {
		t.Error("grants must not leak across tenants")
	}
}
