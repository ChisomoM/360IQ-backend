package db

import (
	"backend/models"

	"gorm.io/gorm"
)

// ContractPermissions are the ContractIQ permission codes and what they allow.
// Opening a contract also needs access to its document under the document rules.
var ContractPermissions = []struct{ Code, Description string }{
	{"contracts.view", "View contracts, their terms, key dates and renewal alerts"},
	{"contracts.manage", "Add contracts, review and correct their terms"},
}

// contractRoleGrants says which system role gets which ContractIQ permission.
var contractRoleGrants = map[string][]string{
	"super_admin": {"contracts.view", "contracts.manage"},
	"admin":       {"contracts.view", "contracts.manage"},
	"user":        {"contracts.view"},
}

// EnsureContractPermissions adds the ContractIQ permissions to a tenant and
// grants them to its system roles, once per tenant (a marker row records it),
// so a grant an admin later revoked is not given back on the next start.
func EnsureContractPermissions(db *gorm.DB, tenantID string) error {
	marker := "contract_permissions_v1:" + tenantID
	done, err := hasMarker(db, marker)
	if err != nil {
		return err
	}
	if done {
		return nil
	}
	for _, p := range ContractPermissions {
		if err := db.Exec(`INSERT INTO permissions (id, created_at, updated_at, tenant_id, code, description)
			SELECT gen_random_uuid(), now(), now(), ?, ?, ?
			WHERE NOT EXISTS (SELECT 1 FROM permissions WHERE tenant_id = ? AND code = ?)`,
			tenantID, p.Code, p.Description, tenantID, p.Code).Error; err != nil {
			return err
		}
	}
	for slug, codes := range contractRoleGrants {
		for _, code := range codes {
			if err := grantToRole(db, tenantID, slug, code); err != nil {
				return err
			}
		}
	}
	return setMarker(db, marker)
}

// EnsureContractPermissionsAllTenants applies EnsureContractPermissions to every
// tenant that has roles, so tenants created before ContractIQ get the permissions.
func EnsureContractPermissionsAllTenants(db *gorm.DB) error {
	var tenantIDs []string
	if err := db.Model(&models.Role{}).Distinct().Pluck("tenant_id", &tenantIDs).Error; err != nil {
		return err
	}
	for _, id := range tenantIDs {
		if err := EnsureContractPermissions(db, id); err != nil {
			return err
		}
	}
	return nil
}
