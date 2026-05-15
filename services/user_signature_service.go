package services

import (
	"errors"

	"backend/models"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// UserSignatureService manages saved signature assets for users.
type UserSignatureService struct{}

func NewUserSignatureService() *UserSignatureService {
	return &UserSignatureService{}
}

// SaveSignatureRequest is the DTO for creating or replacing a saved signature.
type SaveSignatureRequest struct {
	Label         string `json:"label"`
	SignatureType string `json:"signature_type"` // draw | type | image
	SignatureData string `json:"signature_data"` // base64 PNG data URL
	IsDefault     bool   `json:"is_default"`
}

// ListSignatures returns all saved signatures for the given user.
func (s *UserSignatureService) ListSignatures(db *gorm.DB, userID uuid.UUID) ([]models.UserSignature, error) {
	var sigs []models.UserSignature
	if err := db.Where("user_id = ?", userID).Order("is_default desc, created_at desc").Find(&sigs).Error; err != nil {
		return nil, err
	}
	return sigs, nil
}

// SaveSignature persists a new signature record.
// If IsDefault is true, any existing default for the same user is cleared first.
func (s *UserSignatureService) SaveSignature(db *gorm.DB, tenantID string, userID uuid.UUID, req SaveSignatureRequest) (*models.UserSignature, error) {
	if req.SignatureData == "" {
		return nil, errors.New("signature_data is required")
	}

	label := req.Label
	if label == "" {
		label = "My Signature"
	}
	sigType := req.SignatureType
	if sigType == "" {
		sigType = "draw"
	}

	var result *models.UserSignature

	err := db.Transaction(func(tx *gorm.DB) error {
		// Clear any existing default so there is at most one per user.
		if req.IsDefault {
			if err := tx.Model(&models.UserSignature{}).
				Where("user_id = ? AND is_default = true", userID).
				Update("is_default", false).Error; err != nil {
				return err
			}
		}

		sig := models.UserSignature{
			TenantBaseModel: models.TenantBaseModel{TenantID: tenantID},
			UserID:          userID,
			Label:           label,
			SignatureType:   sigType,
			SignatureData:   req.SignatureData,
			IsDefault:       req.IsDefault,
		}
		if err := tx.Create(&sig).Error; err != nil {
			return err
		}
		result = &sig
		return nil
	})
	return result, err
}

// SetDefault marks a specific signature as the default and clears others.
func (s *UserSignatureService) SetDefault(db *gorm.DB, userID, id uuid.UUID) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// Verify ownership
		var sig models.UserSignature
		if err := tx.Where("id = ? AND user_id = ?", id, userID).First(&sig).Error; err != nil {
			return errors.New("signature not found")
		}
		// Clear existing defaults
		if err := tx.Model(&models.UserSignature{}).
			Where("user_id = ? AND is_default = true", userID).
			Update("is_default", false).Error; err != nil {
			return err
		}
		return tx.Model(&sig).Update("is_default", true).Error
	})
}

// DeleteSignature soft-deletes a saved signature after verifying ownership.
func (s *UserSignatureService) DeleteSignature(db *gorm.DB, userID, id uuid.UUID) error {
	result := db.Where("id = ? AND user_id = ?", id, userID).Delete(&models.UserSignature{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return errors.New("signature not found")
	}
	return nil
}
