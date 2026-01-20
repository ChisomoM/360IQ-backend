package services

import (
	"backend/models"
	"errors"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type ApprovalService struct {
}

func NewApprovalService() *ApprovalService {
	return &ApprovalService{}
}

// CreateRequest creates a new approval request
func (s *ApprovalService) CreateRequest(db *gorm.DB, req *models.ApprovalRequest) error {
	if req.ResourceType == "" || req.ResourceID == uuid.Nil {
		return errors.New("resource type and ID are required")
	}
	return db.Create(req).Error
}

// GetRequestByID fetches an approval request with preloaded requester
func (s *ApprovalService) GetRequestByID(db *gorm.DB, id uuid.UUID) (*models.ApprovalRequest, error) {
	var req models.ApprovalRequest
	if err := db.Preload("Requester").First(&req, id).Error; err != nil {
		return nil, err
	}
	return &req, nil
}

// ListRequests returns a list of approval requests based on filters
func (s *ApprovalService) ListRequests(db *gorm.DB, status, approverRole string) ([]models.ApprovalRequest, error) {
	var requests []models.ApprovalRequest
	query := db.Model(&models.ApprovalRequest{}).Preload("Requester")

	if status != "" {
		query = query.Where("status = ?", status)
	}
	if approverRole != "" {
		query = query.Where("approver_role = ?", approverRole)
	}

	if err := query.Find(&requests).Error; err != nil {
		return nil, err
	}
	return requests, nil
}

// UpdateStatus moves the request to a new status
func (s *ApprovalService) UpdateStatus(db *gorm.DB, id uuid.UUID, actorID uuid.UUID, status, comments string) error {
	return db.Transaction(func(tx *gorm.DB) error {
		// 1. Update Request
		updates := map[string]interface{}{
			"status":   status,
			"comments": comments,
		}
		if err := tx.Model(&models.ApprovalRequest{}).Where("id = ?", id).Updates(updates).Error; err != nil {
			return err
		}

		// 2. Create History
		history := models.ApprovalHistory{
			RequestID: id,
			ActorID:   actorID,
			Action:    status,
			Comment:   comments,
		}
		if err := tx.Create(&history).Error; err != nil {
			return err
		}

		return nil
	})
}

// GetRequestsByResource returns approvals for a specific entity
func (s *ApprovalService) GetRequestsByResource(db *gorm.DB, resType string, resID uuid.UUID) ([]models.ApprovalRequest, error) {
	var requests []models.ApprovalRequest
	err := db.Where("resource_type = ? AND resource_id = ?", resType, resID).Find(&requests).Error
	return requests, err
}
