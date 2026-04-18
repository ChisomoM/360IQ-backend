package services

import (
	"backend/models"
	"errors"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type PermissionService struct{}

func NewPermissionService() *PermissionService {
	return &PermissionService{}
}

// ListPermissions fetches all permissions
func (s *PermissionService) ListPermissions(db *gorm.DB) ([]models.Permission, error) {
	var perms []models.Permission
	err := db.Order("code").Find(&perms).Error
	return perms, err
}

// CreatePermission inserts new permission with validation
func (s *PermissionService) CreatePermission(db *gorm.DB, perm *models.Permission) error {
	// Validate code format (Resource.Action)
	if !s.isValidPermissionCode(perm.Code) {
		return errors.New("invalid permission code format: must be Resource.Action (e.g., users.read)")
	}

	return db.Create(perm).Error
}

// GetPermissionByCode fetches single permission
func (s *PermissionService) GetPermissionByCode(db *gorm.DB, code string) (*models.Permission, error) {
	var perm models.Permission
	err := db.Where("code = ?", code).First(&perm).Error
	if err != nil {
		return nil, err
	}
	return &perm, nil
}

// BulkCreatePermissions creates multiple permissions with conflict handling (skip if exists)
func (s *PermissionService) BulkCreatePermissions(db *gorm.DB, perms []models.Permission) error {
	for _, perm := range perms {
		// Validate code format
		if !s.isValidPermissionCode(perm.Code) {
			return errors.New("invalid permission code format: " + perm.Code)
		}

		// Try to create, ignore duplicate errors
		if err := db.Create(&perm).Error; err != nil {
			// Check if it's a unique constraint violation (skip it)
			if strings.Contains(err.Error(), "duplicate key") || strings.Contains(err.Error(), "UNIQUE constraint") {
				continue
			}
			return err
		}
	}
	return nil
}

// GetPermissionsByIDs fetches permissions by IDs
func (s *PermissionService) GetPermissionsByIDs(db *gorm.DB, ids []uuid.UUID) ([]models.Permission, error) {
	var perms []models.Permission
	err := db.Where("id IN ?", ids).Find(&perms).Error
	return perms, err
}

// isValidPermissionCode validates the permission code format (Resource.Action)
func (s *PermissionService) isValidPermissionCode(code string) bool {
	parts := strings.Split(code, ".")
	return len(parts) == 2 && parts[0] != "" && parts[1] != ""
}
