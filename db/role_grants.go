package db

import (
	"fmt"

	"gorm.io/gorm"
)

// rolePermissionTenantType returns the data type of role_permissions.tenant_id:
// the production schema uses uuid, older or test schemas use text.
func rolePermissionTenantType(db *gorm.DB) string {
	var t string
	db.Raw(`SELECT data_type FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = 'role_permissions' AND column_name = 'tenant_id'`).Scan(&t)
	return t
}

// grantToRole gives a tenant's system role (by slug) one permission, if it does
// not have it. It works whether role_permissions.tenant_id is uuid or text. With
// a uuid column a tenant whose id is not a uuid (a legacy slug such as "dims")
// cannot have join rows at all, so nothing is inserted for it.
func grantToRole(db *gorm.DB, tenantID, slug, code string) error {
	expr := "r.tenant_id"
	guard := ""
	if rolePermissionTenantType(db) == "uuid" {
		expr = "r.tenant_id::uuid"
		guard = ` AND r.tenant_id ~* '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'`
	}
	q := fmt.Sprintf(`INSERT INTO role_permissions (role_id, permission_id, tenant_id)
		SELECT r.id, p.id, %s FROM roles r
		JOIN permissions p ON p.tenant_id = r.tenant_id AND p.code = ? AND p.deleted_at IS NULL
		WHERE r.tenant_id = ? AND r.slug = ? AND r.is_system = true AND r.deleted_at IS NULL%s
		AND NOT EXISTS (SELECT 1 FROM role_permissions rp WHERE rp.role_id = r.id AND rp.permission_id = p.id)`, expr, guard)
	return db.Exec(q, code, tenantID, slug).Error
}
