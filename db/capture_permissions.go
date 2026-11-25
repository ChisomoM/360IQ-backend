package db

import (
	"backend/models"

	"gorm.io/gorm"
)

// CapturePermissions are the CaptureIQ permission codes and what they allow.
var CapturePermissions = []struct{ Code, Description string }{
	{"capture.create", "Capture leads: lead form, business card, voice debrief, quick note"},
	{"capture.review", "Review, confirm or reject captured leads in the review inbox"},
}

// captureRoleGrants says which system role gets which CaptureIQ permission.
// Confirming a capture also needs profiles.manage, and seeing other people's
// captures also needs profiles.view_sensitive, so granting these to ordinary
// users does not widen what they can see.
var captureRoleGrants = map[string][]string{
	"super_admin": {"capture.create", "capture.review"},
	"admin":       {"capture.create", "capture.review"},
	"user":        {"capture.create", "capture.review"},
}

// EnsureCapturePermissions adds the CaptureIQ permissions to a tenant and grants
// them to its system roles, once per tenant (a marker row records it). It never
// runs again, so a role that an admin later revoked a permission from is not
// given it back on the next start.
func EnsureCapturePermissions(db *gorm.DB, tenantID string) error {
	marker := "capture_permissions:" + tenantID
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
	if err := grantCapturePermissions(db, tenantID); err != nil {
		return err
	}
	return db.Exec(`INSERT INTO schema_markers (name) VALUES (?) ON CONFLICT DO NOTHING`, marker).Error
}

func grantCapturePermissions(db *gorm.DB, tenantID string) error {
	for _, p := range CapturePermissions {
		if err := db.Exec(`INSERT INTO permissions (id, created_at, updated_at, tenant_id, code, description)
			SELECT gen_random_uuid(), now(), now(), ?, ?, ?
			WHERE NOT EXISTS (SELECT 1 FROM permissions WHERE tenant_id = ? AND code = ?)`,
			tenantID, p.Code, p.Description, tenantID, p.Code).Error; err != nil {
			return err
		}
	}
	for slug, codes := range captureRoleGrants {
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

// EnsureCapturePermissionsAllTenants applies EnsureCapturePermissions to every
// tenant that has roles, so tenants created before CaptureIQ get the permissions.
func EnsureCapturePermissionsAllTenants(db *gorm.DB) error {
	var tenantIDs []string
	if err := db.Model(&models.Role{}).Distinct().Pluck("tenant_id", &tenantIDs).Error; err != nil {
		return err
	}
	for _, id := range tenantIDs {
		if err := EnsureCapturePermissions(db, id); err != nil {
			return err
		}
	}
	return nil
}
