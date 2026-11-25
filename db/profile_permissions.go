package db

import (
	"backend/models"

	"gorm.io/gorm"
)

// ProfilePermissions are the ProfileIQ permission codes and what they allow.
var ProfilePermissions = []struct{ Code, Description string }{
	{"profiles.view", "View people and company profiles"},
	{"profiles.manage", "Create and edit people and company profiles"},
	{"profiles.merge", "Merge duplicate profiles and undo merges"},
	{"profiles.view_sensitive", "See unmasked phone, email and notes on profiles"},
}

// profileRoleGrants says which system role gets which ProfileIQ permission.
// Regular users can work with profiles but see sensitive values masked.
var profileRoleGrants = map[string][]string{
	"super_admin": {"profiles.view", "profiles.manage", "profiles.merge", "profiles.view_sensitive"},
	"admin":       {"profiles.view", "profiles.manage", "profiles.merge", "profiles.view_sensitive"},
	"user":        {"profiles.view", "profiles.manage"},
}

// EnsureProfilePermissions adds the ProfileIQ permissions to a tenant and grants
// them to its system roles, once per tenant (a marker row records it), so a
// permission an admin later revoked is not granted again on the next start.
func EnsureProfilePermissions(db *gorm.DB, tenantID string) error {
	marker := "profile_permissions:" + tenantID
	if err := db.Exec(`CREATE TABLE IF NOT EXISTS schema_markers (name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`).Error; err != nil {
		return err
	}
	var done int64
	if err := db.Raw(`SELECT COUNT(*) FROM schema_markers WHERE name = ?`, marker).Scan(&done).Error; err != nil {
		return err
	}
	if done > 0 {
		return nil
	}
	if err := grantProfilePermissions(db, tenantID); err != nil {
		return err
	}
	return db.Exec(`INSERT INTO schema_markers (name) VALUES (?) ON CONFLICT DO NOTHING`, marker).Error
}

func grantProfilePermissions(db *gorm.DB, tenantID string) error {
	for _, p := range ProfilePermissions {
		if err := db.Exec(`INSERT INTO permissions (id, created_at, updated_at, tenant_id, code, description)
			SELECT gen_random_uuid(), now(), now(), ?, ?, ?
			WHERE NOT EXISTS (SELECT 1 FROM permissions WHERE tenant_id = ? AND code = ?)`,
			tenantID, p.Code, p.Description, tenantID, p.Code).Error; err != nil {
			return err
		}
	}
	for slug, codes := range profileRoleGrants {
		for _, code := range codes {
			if err := db.Exec(`INSERT INTO role_permissions (role_id, permission_id, tenant_id)
				SELECT r.id, p.id, r.tenant_id FROM roles r
				JOIN permissions p ON p.tenant_id = r.tenant_id AND p.code = ? AND p.deleted_at IS NULL
				WHERE r.tenant_id = ? AND r.slug = ? AND r.is_system = true AND r.deleted_at IS NULL
				AND NOT EXISTS (SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id)`,
				code, tenantID, slug).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

// EnsureProfilePermissionsAllTenants applies EnsureProfilePermissions to every
// tenant that has roles, so tenants created before ProfileIQ get the permissions.
func EnsureProfilePermissionsAllTenants(db *gorm.DB) error {
	var tenantIDs []string
	if err := db.Model(&models.Role{}).Distinct().Pluck("tenant_id", &tenantIDs).Error; err != nil {
		return err
	}
	for _, id := range tenantIDs {
		if err := EnsureProfilePermissions(db, id); err != nil {
			return err
		}
	}
	return nil
}
