package db

import (
	"testing"

	"backend/internal/testdb"
	"backend/models"
)

func TestEnsureCapturePermissionsForExistingAndNewTenants(t *testing.T) {
	db := testdb.NewBase(t)
	for _, tenant := range []string{"old-tenant", "new-tenant"} {
		for _, slug := range []string{"super_admin", "admin", "user", "guest"} {
			if err := db.Create(&models.Role{TenantID: tenant, Slug: slug, Name: slug, IsSystem: true}).Error; err != nil {
				t.Fatal(err)
			}
		}
	}
	var userRole models.Role
	db.First(&userRole, "tenant_id = ? AND slug = ?", "old-tenant", "user")
	perm := models.Permission{TenantID: "old-tenant", Code: "documents.read", Description: "x"}
	db.Create(&perm)
	if err := db.Exec("INSERT INTO role_permissions (role_id, permission_id, tenant_id) VALUES (?, ?, ?)", userRole.ID, perm.ID, "old-tenant").Error; err != nil {
		t.Fatal(err)
	}

	for run := 0; run < 2; run++ { // idempotent
		if err := EnsureCapturePermissionsAllTenants(db); err != nil {
			t.Fatal(err)
		}
	}
	for _, tenant := range []string{"old-tenant", "new-tenant"} {
		for _, p := range CapturePermissions {
			var n int64
			db.Model(&models.Permission{}).Where("tenant_id = ? AND code = ?", tenant, p.Code).Count(&n)
			if n != 1 {
				t.Fatalf("%s: permission %s exists %d times", tenant, p.Code, n)
			}
			for _, slug := range []string{"super_admin", "admin", "user"} {
				if !roleHas(t, db, tenant, slug, p.Code) {
					t.Errorf("%s %s should have %s", tenant, slug, p.Code)
				}
			}
			if roleHas(t, db, tenant, "guest", p.Code) {
				t.Errorf("%s guest must not have %s", tenant, p.Code)
			}
		}
	}
	if !roleHas(t, db, "old-tenant", "user", "documents.read") {
		t.Error("existing grants must not be removed")
	}
	if roleHas(t, db, "new-tenant", "user", "documents.read") {
		t.Error("grants must not leak across tenants")
	}
}

// M11: a permission revoked by an admin is not granted again on the next start.
func TestCapturePermissionsGrantedOnceAndRevocationSticks(t *testing.T) {
	db := testdb.NewBase(t)
	for _, slug := range []string{"admin", "user"} {
		if err := db.Create(&models.Role{TenantID: "t-once", Slug: slug, Name: slug, IsSystem: true}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := EnsureCapturePermissionsAllTenants(db); err != nil {
		t.Fatal(err)
	}
	if !roleHas(t, db, "t-once", "user", "capture.review") {
		t.Fatal("first start grants it")
	}
	if err := db.Exec(`DELETE FROM role_permissions WHERE tenant_id = ? AND permission_id IN (SELECT id FROM permissions WHERE tenant_id = ? AND code = 'capture.review')`, "t-once", "t-once").Error; err != nil {
		t.Fatal(err)
	}
	if err := EnsureCapturePermissionsAllTenants(db); err != nil {
		t.Fatal(err)
	}
	if roleHas(t, db, "t-once", "user", "capture.review") {
		t.Error("a revoked permission came back on restart")
	}
}

// M11: the same holds for ProfileIQ permissions.
func TestProfilePermissionsGrantedOnceAndRevocationSticks(t *testing.T) {
	db := testdb.NewBase(t)
	if err := db.Create(&models.Role{TenantID: "t-prof", Slug: "user", Name: "user", IsSystem: true}).Error; err != nil {
		t.Fatal(err)
	}
	if err := EnsureProfilePermissions(db, "t-prof"); err != nil {
		t.Fatal(err)
	}
	if !roleHas(t, db, "t-prof", "user", "profiles.manage") {
		t.Fatal("first run grants it")
	}
	db.Exec(`DELETE FROM role_permissions WHERE tenant_id = ? AND permission_id IN (SELECT id FROM permissions WHERE tenant_id = ? AND code = 'profiles.manage')`, "t-prof", "t-prof")
	if err := EnsureProfilePermissions(db, "t-prof"); err != nil {
		t.Fatal(err)
	}
	if roleHas(t, db, "t-prof", "user", "profiles.manage") {
		t.Error("a revoked permission came back")
	}
}
