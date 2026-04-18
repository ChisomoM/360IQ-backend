package services

import (
	"backend/models"
	"errors"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type UserOverrideService struct{}

func NewUserOverrideService() *UserOverrideService {
	return &UserOverrideService{}
}

// CreateOverride creates or updates permission override (upsert semantics)
func (s *UserOverrideService) CreateOverride(db *gorm.DB, userID uuid.UUID, permissionID uuid.UUID, granted bool) (*models.UserPermissionOverride, error) {
	// Verify permission exists
	var perm models.Permission
	if err := db.First(&perm, permissionID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("permission not found")
		}
		return nil, err
	}

	// Verify user exists
	var user models.User
	if err := db.First(&user, userID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("user not found")
		}
		return nil, err
	}

	// Check if override already exists
	var override models.UserPermissionOverride
	err := db.Where("user_id = ? AND permission_id = ?", userID, permissionID).First(&override).Error
	if err == nil {
		// Update existing override
		override.Granted = granted
		if err := db.Save(&override).Error; err != nil {
			return nil, err
		}
		return &override, nil
	}

	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}

	// Create new override
	override = models.UserPermissionOverride{
		UserID:       userID,
		PermissionID: permissionID,
		Granted:      granted,
	}

	if err := db.Create(&override).Error; err != nil {
		return nil, err
	}

	return &override, nil
}

// GetUserOverrides lists all overrides for user
func (s *UserOverrideService) GetUserOverrides(db *gorm.DB, userID uuid.UUID) ([]models.UserPermissionOverride, error) {
	var overrides []models.UserPermissionOverride
	err := db.Preload("Permission").Where("user_id = ?", userID).Find(&overrides).Error
	return overrides, err
}

// DeleteOverride soft deletes an override
func (s *UserOverrideService) DeleteOverride(db *gorm.DB, overrideID uuid.UUID) error {
	return db.Delete(&models.UserPermissionOverride{}, overrideID).Error
}

// DeleteAllUserOverrides clears all overrides for user (transaction-wrapped)
func (s *UserOverrideService) DeleteAllUserOverrides(db *gorm.DB, userID uuid.UUID) error {
	return db.Transaction(func(tx *gorm.DB) error {
		return tx.Where("user_id = ?", userID).Delete(&models.UserPermissionOverride{}).Error
	})
}

// GetOverrideByID fetches a single override by ID
func (s *UserOverrideService) GetOverrideByID(db *gorm.DB, overrideID uuid.UUID) (*models.UserPermissionOverride, error) {
	var override models.UserPermissionOverride
	err := db.Preload("Permission").First(&override, overrideID).Error
	if err != nil {
		return nil, err
	}
	return &override, nil
}
