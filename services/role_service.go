package services

import (
	"backend/models"
	"errors"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type RoleService struct {
}

func NewRoleService() *RoleService {
	return &RoleService{}
}

// ListRoles returns all roles with permissions
func (s *RoleService) ListRoles(db *gorm.DB) ([]models.Role, error) {
	var roles []models.Role
	err := db.Preload("Permissions").Find(&roles).Error
	return roles, err
}

// GetRole returns a specific role
func (s *RoleService) GetRole(db *gorm.DB, id uuid.UUID) (*models.Role, error) {
	var role models.Role
	if err := db.Preload("Permissions").First(&role, id).Error; err != nil {
		return nil, err
	}
	return &role, nil
}

// CreateRole creates a new role with a specific tier level
func (s *RoleService) CreateRole(db *gorm.DB, role *models.Role, permissionIDs []uuid.UUID) error {
	// Validate Level
	validLevels := map[string]bool{"global": true, "provincial": true, "district": true}
	if !validLevels[role.Level] {
		return errors.New("invalid role level: must be global, provincial, or district")
	}

	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(role).Error; err != nil {
			return err
		}

		if len(permissionIDs) > 0 {
			var perms []models.Permission
			if err := tx.Where("id IN ?", permissionIDs).Find(&perms).Error; err != nil {
				return err
			}
			if err := tx.Model(role).Association("Permissions").Replace(perms); err != nil {
				return err
			}
		}
		return nil
	})
}

// UpdateRole updates role details and its permission mapping
func (s *RoleService) UpdateRole(db *gorm.DB, id uuid.UUID, updates models.Role, permissionIDs []uuid.UUID) error {
	var role models.Role
	if err := db.First(&role, id).Error; err != nil {
		return err
	}

	// Prevent changing super_admin name for safety
	if role.Name == "super_admin" && updates.Name != "" && updates.Name != "super_admin" {
		return errors.New("cannot rename super_admin role")
	}

	return db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&role).Updates(updates).Error; err != nil {
			return err
		}

		if permissionIDs != nil {
			var perms []models.Permission
			if err := tx.Where("id IN ?", permissionIDs).Find(&perms).Error; err != nil {
				return err
			}
			if err := tx.Model(&role).Association("Permissions").Replace(perms); err != nil {
				return err
			}
		}
		return nil
	})
}

// ListPermissions returns all available permissions for role building
func (s *RoleService) ListPermissions(db *gorm.DB) ([]models.Permission, error) {
	var perms []models.Permission
	err := db.Order("category, code").Find(&perms).Error
	return perms, err
}
