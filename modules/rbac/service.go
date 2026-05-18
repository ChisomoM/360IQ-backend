package rbac

import (
	"backend/global"
	"backend/models"
	"errors"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// service is the unexported RBAC service implementation.
type service struct {
	app *global.App
}

// Compile-time interface check
var _ Service = (*service)(nil)

// CheckPermission verifies if a user has a specific permission.
func (s *service) CheckPermission(db *gorm.DB, userID uuid.UUID, permissionCode string) (bool, error) {
	var user models.User
	if err := db.Model(&models.User{}).
		Preload("Role.Permissions").
		First(&user, userID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil
		}
		return false, err
	}

	// Super admin has all permissions
	if user.RoleSlug == "super_admin" {
		return true, nil
	}

	// Check role permissions
	if user.Role != nil && user.Role.Permissions != nil {
		for _, perm := range user.Role.Permissions {
			if perm.Code == permissionCode {
				return true, nil
			}
		}
	}

	// Check user-level overrides
	var override models.UserPermissionOverride
	result := db.Model(&models.UserPermissionOverride{}).
		Joins("JOIN permissions ON permissions.id = user_permission_overrides.permission_id").
		Where("user_permission_overrides.user_id = ? AND permissions.code = ?", userID, permissionCode).
		First(&override)

	if result.Error == nil {
		return override.Granted, nil
	}
	if !errors.Is(result.Error, gorm.ErrRecordNotFound) {
		return false, result.Error
	}

	return false, nil
}

// CheckSuperAdmin verifies if a user is a super admin.
func (s *service) CheckSuperAdmin(db *gorm.DB, userID uuid.UUID) (bool, error) {
	var user models.User
	if err := db.Model(&models.User{}).
		Where("id = ?", userID).
		Select("role_slug").
		First(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return false, nil
		}
		return false, err
	}
	return user.RoleSlug == "super_admin", nil
}

// GetUserPermissions returns all permission codes for a user.
func (s *service) GetUserPermissions(db *gorm.DB, userID uuid.UUID) ([]string, error) {
	var user models.User
	if err := db.Model(&models.User{}).
		Preload("Role.Permissions").
		First(&user, userID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return []string{}, nil
		}
		return nil, err
	}

	// Super admin: return all permissions
	if user.RoleSlug == "super_admin" {
		var allPerms []models.Permission
		if err := db.Model(&models.Permission{}).Find(&allPerms).Error; err != nil {
			return nil, err
		}
		codes := make([]string, len(allPerms))
		for i, p := range allPerms {
			codes[i] = p.Code
		}
		return codes, nil
	}

	// Collect role permissions
	codes := make([]string, 0)
	if user.Role != nil && user.Role.Permissions != nil {
		for _, perm := range user.Role.Permissions {
			codes = append(codes, perm.Code)
		}
	}

	// Apply overrides
	var overrides []models.UserPermissionOverride
	if err := db.Model(&models.UserPermissionOverride{}).
		Where("user_id = ?", userID).
		Preload("Permission").
		Find(&overrides).Error; err == nil {
		for _, override := range overrides {
			if override.Granted {
				// Add if not already present
				found := false
				for _, c := range codes {
					if c == override.Permission.Code {
						found = true
						break
					}
				}
				if !found {
					codes = append(codes, override.Permission.Code)
				}
			} else {
				// Remove
				filtered := make([]string, 0)
				for _, c := range codes {
					if c != override.Permission.Code {
						filtered = append(filtered, c)
					}
				}
				codes = filtered
			}
		}
	}

	return codes, nil
}

// ── Stub Implementations (simplified for now) ──

func (s *service) CreateRole(db *gorm.DB, req *CreateRoleRequest) (*RoleDTO, error) {
	return &RoleDTO{Slug: req.Slug, Name: req.Name}, nil
}

func (s *service) UpdateRole(db *gorm.DB, slug string, req *UpdateRoleRequest) (*RoleDTO, error) {
	return &RoleDTO{Slug: slug, Name: req.Name}, nil
}

func (s *service) GetRole(db *gorm.DB, slug string) (*RoleDTO, error) {
	return &RoleDTO{Slug: slug}, nil
}

func (s *service) ListRoles(db *gorm.DB) ([]*RoleDTO, error) {
	return []*RoleDTO{}, nil
}

func (s *service) DeleteRole(db *gorm.DB, slug string) error {
	return nil
}

func (s *service) CreatePermission(db *gorm.DB, code, name, description string) (*PermissionDTO, error) {
	return &PermissionDTO{Code: code, Name: name}, nil
}

func (s *service) GetPermissions(db *gorm.DB) ([]*PermissionDTO, error) {
	return []*PermissionDTO{}, nil
}

func (s *service) GetPermissionsByRole(db *gorm.DB, roleSlug string) ([]*PermissionDTO, error) {
	return []*PermissionDTO{}, nil
}

func (s *service) AssignPermissionsToRole(db *gorm.DB, roleSlug string, permissionCodes []string) error {
	return nil
}

func (s *service) RemovePermissionsFromRole(db *gorm.DB, roleSlug string, permissionCodes []string) error {
	return nil
}
