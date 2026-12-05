package db

import (
	"backend/models"

	"gorm.io/gorm"
)

// DealPermissions are the deal permission codes and what they allow. Seeing a
// deal also needs it to be in the user's scope: their own, their departments'
// or, with deals.view_all, every deal.
var DealPermissions = []struct{ Code, Description string }{
	{"deals.view", "View deals in your scope, their committee, timeline and history"},
	{"deals.manage", "Create and edit deals, move them between stages, add notes"},
	{"deals.view_value", "See deal values and totals. Without it they are masked"},
	{"deals.view_all", "See every deal in the organisation, not only your own and your departments'"},
	{"deals.override_gate", "Move a deal past a stage gate, with a recorded reason"},
	{"deals.configure", "Set up deal stages, gates, loss reasons and exchange rates"},
}

// dealRoleGrants says which system role gets which deal permission.
var dealRoleGrants = map[string][]string{
	"super_admin": {"deals.view", "deals.manage", "deals.view_value", "deals.view_all", "deals.override_gate", "deals.configure"},
	"admin":       {"deals.view", "deals.manage", "deals.view_value", "deals.view_all", "deals.override_gate", "deals.configure"},
	"user":        {"deals.view", "deals.manage", "deals.view_value"},
}

// EnsureDealPermissions adds the deal permissions to a tenant and grants them to
// its system roles, once per tenant (a marker row records it), so a grant an
// admin later revoked is not given back on the next start.
func EnsureDealPermissions(db *gorm.DB, tenantID string) error {
	marker := "deal_permissions_v1:" + tenantID
	done, err := hasMarker(db, marker)
	if err != nil {
		return err
	}
	if done {
		return nil
	}
	for _, p := range DealPermissions {
		if err := db.Exec(`INSERT INTO permissions (id, created_at, updated_at, tenant_id, code, description)
			SELECT gen_random_uuid(), now(), now(), ?, ?, ?
			WHERE NOT EXISTS (SELECT 1 FROM permissions WHERE tenant_id = ? AND code = ?)`,
			tenantID, p.Code, p.Description, tenantID, p.Code).Error; err != nil {
			return err
		}
	}
	for slug, codes := range dealRoleGrants {
		for _, code := range codes {
			if err := grantToRole(db, tenantID, slug, code); err != nil {
				return err
			}
		}
	}
	return setMarker(db, marker)
}

// EnsureDealPermissionsAllTenants applies EnsureDealPermissions to every tenant
// that has roles, so tenants created before deals get the permissions.
func EnsureDealPermissionsAllTenants(db *gorm.DB) error {
	var tenantIDs []string
	if err := db.Model(&models.Role{}).Distinct().Pluck("tenant_id", &tenantIDs).Error; err != nil {
		return err
	}
	for _, id := range tenantIDs {
		if err := EnsureDealPermissions(db, id); err != nil {
			return err
		}
	}
	return nil
}
