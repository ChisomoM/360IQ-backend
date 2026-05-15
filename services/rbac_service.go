package services

import (
	"backend/models"
	"errors"
	"fmt"
	"log"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Role semantics in this service:
//
// Roles are PER-TENANT. The `roles` table carries a `tenant_id` column and
// every system role (super_admin, admin, user) is seeded once per tenant.
// Uniqueness is therefore (tenant_id, slug), not (slug). All callers must
// pass a tenant-scoped *gorm.DB — the middleware-scoped session that already
// carries WHERE tenant_id = ?. Do NOT introduce Session(&gorm.Session{NewDB: true})
// here; that would strip the tenant scope and let one tenant address another
// tenant's roles by slug collision.
//
// The same applies to permissions and role_permissions: scoped per tenant,
// joined within the tenant boundary.

type RBACService struct{}

func NewRBACService() *RBACService {
	return &RBACService{}
}

// GetRoleBySlug fetches a role by its slug with all permissions preloaded
// Only works for system roles (is_system = true)
func (s *RBACService) GetRoleBySlug(db *gorm.DB, slug string) (*models.Role, error) {
	var role models.Role
	err := db.Preload("Permissions").Where("slug = ? AND is_system = ?", slug, true).First(&role).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, fmt.Errorf("system role not found: %s", slug)
		}
		return nil, err
	}
	return &role, nil
}

// ListRoles fetches all 3 system roles with permissions
func (s *RBACService) ListRoles(db *gorm.DB) ([]models.Role, error) {
	var roles []models.Role
	err := db.Preload("Permissions").Where("is_system = ?", true).Find(&roles).Error
	return roles, err
}

// UpdateRolePermissions updates permissions for admin/user roles only
// Rejects modifications to super_admin role
func (s *RBACService) UpdateRolePermissions(db *gorm.DB, roleSlug string, permissionIDs []uuid.UUID) error {
	// Log input parameters
	log.Printf("UpdateRolePermissions called with roleSlug: %s, permissionIDs count: %d", roleSlug, len(permissionIDs))
	for i, id := range permissionIDs {
		log.Printf("  permissionID[%d]: %s", i, id.String())
	}

	if roleSlug == "super_admin" {
		log.Printf("Rejecting update for super_admin role")
		return errors.New("system roles cannot be modified")
	}

	log.Printf("Looking up role with slug: %s", roleSlug)
	var role models.Role
	err := db.Where("slug = ? AND is_system = ?", roleSlug, true).First(&role).Error
	if err != nil {
		log.Printf("Error looking up role: %v", err)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			log.Printf("Role not found: %s", roleSlug)
			return fmt.Errorf("role not found: %s", roleSlug)
		}
		log.Printf("Other error during role lookup: %v", err)
		return err
	}
	log.Printf("Found role: ID=%s, Name=%s", role.ID.String(), role.Name)

	log.Printf("Starting transaction to update permissions")
	return db.Transaction(func(tx *gorm.DB) error {
		log.Printf("Fetching permissions with IDs...")
		// Fetch permissions
		var perms []models.Permission
		if err := tx.Where("id IN ?", permissionIDs).Find(&perms).Error; err != nil {
			log.Printf("Error fetching permissions: %v", err)
			return err
		}
		log.Printf("Found %d permissions out of %d requested", len(perms), len(permissionIDs))
		for i, perm := range perms {
			log.Printf("  Found permission[%d]: ID=%s, Code=%s", i, perm.ID.String(), perm.Code)
		}

		log.Printf("Getting current permissions for role...")
		var currentPerms []models.Permission
		if err := tx.Model(&role).Association("Permissions").Find(&currentPerms); err != nil {
			log.Printf("Error getting current permissions: %v", err)
			return err
		}
		log.Printf("Role currently has %d permissions", len(currentPerms))

		// Create maps for efficient lookup
		currentPermMap := make(map[uuid.UUID]bool)
		for _, perm := range currentPerms {
			currentPermMap[perm.ID] = true
		}

		newPermMap := make(map[uuid.UUID]models.Permission)
		for _, perm := range perms {
			newPermMap[perm.ID] = perm
		}

		// Find permissions to remove (in current but not in new)
		var toRemove []uuid.UUID
		for _, perm := range currentPerms {
			if _, exists := newPermMap[perm.ID]; !exists {
				toRemove = append(toRemove, perm.ID)
			}
		}

		// Find permissions to add (in new but not in current)
		var toAdd []models.Permission
		for _, perm := range perms {
			if !currentPermMap[perm.ID] {
				toAdd = append(toAdd, perm)
			}
		}

		log.Printf("Permissions to remove: %d, to add: %d", len(toRemove), len(toAdd))

		// Remove permissions that are no longer needed.
		// tenant_id is included in the predicate as defense-in-depth: even though
		// (role_id, permission_id) is unique within a tenant, raw SQL bypasses the
		// gorm middleware's tenant scope, so we filter explicitly here.
		if len(toRemove) > 0 {
			for _, permID := range toRemove {
				log.Printf("Removing permission: %s", permID.String())
				if err := tx.Exec(
					"DELETE FROM role_permissions WHERE role_id = ? AND permission_id = ? AND tenant_id = ?",
					role.ID, permID, role.TenantID,
				).Error; err != nil {
					log.Printf("Error removing permission %s: %v", permID.String(), err)
					return err
				}
			}
		}

		// Add new permissions
		if len(toAdd) > 0 {
			for _, perm := range toAdd {
				log.Printf("Adding permission: %s (%s)", perm.ID.String(), perm.Code)
				if err := tx.Exec("INSERT INTO role_permissions (role_id, permission_id, tenant_id) VALUES (?, ?, ?::uuid)", role.ID, perm.ID, role.TenantID).Error; err != nil {
					log.Printf("Error adding permission %s: %v", perm.ID.String(), err)
					return err
				}
			}
		}

		// Verify the final count
		finalCount := tx.Model(&role).Association("Permissions").Count()
		log.Printf("Role now has %d permission associations", finalCount)

		log.Printf("Successfully updated permissions for role %s", roleSlug)

		return nil
	})
}

// GrantPermissionToRole grants a specific permission to a role
func (s *RBACService) GrantPermissionToRole(db *gorm.DB, roleSlug string, permissionID uuid.UUID) error {
	log.Printf("[GrantPermissionToRole] START: roleSlug=%s, permissionID=%s", roleSlug, permissionID.String())
	
	if roleSlug == "super_admin" {
		return errors.New("system roles cannot be modified")
	}

	// Verify permission exists (tenant scope applied by middleware-scoped db)
	var perm models.Permission
	if err := db.Where("id = ?", permissionID).First(&perm).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			log.Printf("[GrantPermissionToRole] Permission not found: %s", permissionID.String())
			return fmt.Errorf("permission not found: %s", permissionID.String())
		}
		return err
	}
	log.Printf("[GrantPermissionToRole] Found permission: ID=%s, Code=%s", perm.ID.String(), perm.Code)

	var role models.Role
	err := db.Where("slug = ? AND is_system = ?", roleSlug, true).First(&role).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("role not found: %s", roleSlug)
		}
		return err
	}
	log.Printf("[GrantPermissionToRole] Found role: ID=%s, Name=%s", role.ID.String(), role.Name)

	return db.Transaction(func(tx *gorm.DB) error {
		// Check if permission already exists using GORM (will apply tenant scoping via middleware)
		var exists int64
		if err := tx.Table("role_permissions").Where("role_id = ? AND permission_id = ?", role.ID, permissionID).Count(&exists).Error; err != nil {
			log.Printf("[GrantPermissionToRole] Error checking existence: %v", err)
			return err
		}

		if exists > 0 {
			log.Printf("[GrantPermissionToRole] Permission already granted: roleID=%s, permissionID=%s", role.ID.String(), permissionID.String())
			return nil // Already granted, no-op
		}

		// Grant the permission
		result := tx.Exec("INSERT INTO role_permissions (role_id, permission_id, tenant_id) VALUES (?, ?, ?::uuid)", role.ID, permissionID, role.TenantID)
		if result.Error != nil {
			log.Printf("[GrantPermissionToRole] Error inserting: %v", result.Error)
			return result.Error
		}
		log.Printf("[GrantPermissionToRole] Inserted %d rows. Role: %s, Permission: %s", result.RowsAffected, role.ID.String(), permissionID.String())

		// Verify the insert worked using GORM (will apply tenant scoping via middleware)
		var checkExists int64
		if err := tx.Table("role_permissions").Where("role_id = ? AND permission_id = ?", role.ID, permissionID).Count(&checkExists).Error; err != nil {
			log.Printf("[GrantPermissionToRole] Error verifying insert: %v", err)
			return err
		}
		log.Printf("[GrantPermissionToRole] Verification: exists=%d", checkExists)

		log.Printf("[GrantPermissionToRole] SUCCESS")
		return nil
	})
}

// RevokePermissionFromRole revokes a specific permission from a role
func (s *RBACService) RevokePermissionFromRole(db *gorm.DB, roleSlug string, permissionID uuid.UUID) error {
	log.Printf("[RevokePermissionFromRole] START: roleSlug=%s, permissionID=%s", roleSlug, permissionID.String())
	
	if roleSlug == "super_admin" {
		return errors.New("system roles cannot be modified")
	}

	// Verify permission exists (tenant scope applied by middleware-scoped db)
	var perm models.Permission
	if err := db.Where("id = ?", permissionID).First(&perm).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			log.Printf("[RevokePermissionFromRole] Permission not found: %s", permissionID.String())
			return fmt.Errorf("permission not found: %s", permissionID.String())
		}
		return err
	}
	log.Printf("[RevokePermissionFromRole] Found permission: ID=%s, Code=%s", perm.ID.String(), perm.Code)

	var role models.Role
	err := db.Where("slug = ? AND is_system = ?", roleSlug, true).First(&role).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("role not found: %s", roleSlug)
		}
		return err
	}
	log.Printf("[RevokePermissionFromRole] Found role: ID=%s, Name=%s", role.ID.String(), role.Name)

	return db.Transaction(func(tx *gorm.DB) error {
		// Revoke the permission. tenant_id is included to ensure raw SQL stays
		// inside the role's tenant boundary (cf. Task 1.4d in the hardening plan).
		result := tx.Exec(
			"DELETE FROM role_permissions WHERE role_id = ? AND permission_id = ? AND tenant_id = ?",
			role.ID, permissionID, role.TenantID,
		)
		if result.Error != nil {
			log.Printf("[RevokePermissionFromRole] Error deleting: %v", result.Error)
			return result.Error
		}
		log.Printf("[RevokePermissionFromRole] Deleted %d rows. Role: %s, Permission: %s", result.RowsAffected, role.ID.String(), permissionID.String())

		// Verify the delete worked using GORM (will apply tenant scoping via middleware)
		var stillExists int64
		if err := tx.Table("role_permissions").Where("role_id = ? AND permission_id = ?", role.ID, permissionID).Count(&stillExists).Error; err != nil {
			log.Printf("[RevokePermissionFromRole] Error verifying delete: %v", err)
			return err
		}
		log.Printf("[RevokePermissionFromRole] Verification: stillExists=%d", stillExists)

		log.Printf("[RevokePermissionFromRole] SUCCESS")
		return nil
	})
}

// ResolveUserPermissions returns final permission codes for a user
// Combines: base role permissions + override grants - override denials
// Super admins get all tenant-scoped permissions (not cross-tenant)
func (s *RBACService) ResolveUserPermissions(db *gorm.DB, tenantID string, userID uuid.UUID) ([]string, error) {
	// Fetch user with permission overrides. The middleware-scoped db already
	// carries WHERE tenant_id = ?; the explicit predicate is kept as
	// defense-in-depth so this stays correct if the function is ever called
	// with a non-scoped db (e.g. from a background job).
	var user models.User
	err := db.
		Preload("PermissionOverrides.Permission").
		Where("tenant_id = ?", tenantID).
		First(&user, userID).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("user not found")
		}
		return nil, err
	}

	// Check if super admin - bypass everything but still scope to tenant
	isSuperAdmin, _ := s.CheckSuperAdmin(db, userID)
	if isSuperAdmin {
		// Return all tenant-scoped permissions only
		var allPerms []models.Permission
		if err := db.Where("tenant_id = ?", tenantID).Find(&allPerms).Error; err != nil {
			return nil, err
		}
		permCodes := make([]string, len(allPerms))
		for i, p := range allPerms {
			permCodes[i] = p.Code
		}
		return permCodes, nil
	}

	// Fetch role by slug to get permissions. Roles are per-tenant so the
	// middleware-scoped db's WHERE tenant_id = ? must remain in effect.
	// We add an explicit tenant_id predicate as defense-in-depth.
	var role models.Role
	err = db.
		Preload("Permissions").
		Where("tenant_id = ? AND slug = ? AND is_system = ?", tenantID, user.RoleSlug, true).
		First(&role).Error
	if err != nil {
		return nil, errors.New("role not found for slug: " + user.RoleSlug)
	}

	// Build permission map from role
	permMap := make(map[string]bool)
	for _, p := range role.Permissions {
		permMap[p.Code] = true
	}

	// Apply overrides
	for _, override := range user.PermissionOverrides {
		if override.Granted {
			permMap[override.Permission.Code] = true
		} else {
			delete(permMap, override.Permission.Code)
		}
	}

	// Convert map to slice
	permCodes := make([]string, 0, len(permMap))
	for code := range permMap {
		permCodes = append(permCodes, code)
	}

	return permCodes, nil
}

// HasPermission checks if user has a specific permission after resolving overrides (scoped to tenant)
func (s *RBACService) HasPermission(db *gorm.DB, tenantID string, userID uuid.UUID, permissionCode string) (bool, error) {
	// Check super admin first
	isSuperAdmin, err := s.CheckSuperAdmin(db, userID)
	if err != nil {
		return false, err
	}
	if isSuperAdmin {
		return true, nil
	}

	// Resolve all permissions for this tenant
	perms, err := s.ResolveUserPermissions(db, tenantID, userID)
	if err != nil {
		return false, err
	}

	// Check if permission exists in resolved list
	for _, p := range perms {
		if p == permissionCode {
			return true, nil
		}
	}

	return false, nil
}

// CheckSuperAdmin returns true if user has super_admin role
func (s *RBACService) CheckSuperAdmin(db *gorm.DB, userID uuid.UUID) (bool, error) {
	var user models.User
	err := db.Select("role_slug").First(&user, userID).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, errors.New("user not found")
		}
		return false, err
	}

	return user.RoleSlug == "super_admin", nil
}
