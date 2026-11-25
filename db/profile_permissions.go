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
	marker := "profile_permissions_v2:" + tenantID
	done, err := hasMarker(db, marker)
	if err != nil {
		return err
	}
	if done {
		return nil
	}
	if err := grantProfilePermissions(db, tenantID); err != nil {
		return err
	}
	return setMarker(db, marker)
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
			if err := grantToRole(db, tenantID, slug, code); err != nil {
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
