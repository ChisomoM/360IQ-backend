package services

import (
	"backend/models"
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type PartnershipService struct {
	approvalService *ApprovalService
}

func NewPartnershipService(approvalService *ApprovalService) *PartnershipService {
	return &PartnershipService{
		approvalService: approvalService,
	}
}

// CreatePartnership creates a new partnership
func (s *PartnershipService) CreatePartnership(db *gorm.DB, partnership *models.Partnership) error {
	p := partnership
	p.Status = "pending" // All new partnerships start as pending approval
	if err := db.Create(p).Error; err != nil {
		return err
	}

	// Create Approval Request
	approval := models.ApprovalRequest{
		Type:         "PARTNERSHIP_APPROVAL",
		Status:       "pending",
		ResourceType: "partnerships",
		ResourceID:   p.ID,
		ApproverRole: "admin",
		Priority:     "medium",
		RequesterID:  p.CreatedByID,
		Comments:     "New partnership created: " + p.Name,
	}
	s.approvalService.CreateRequest(db, &approval)

	return nil
}

// GetPartnershipByID fetches a partnership by ID
func (s *PartnershipService) GetPartnershipByID(db *gorm.DB, id uuid.UUID) (*models.Partnership, error) {
	var partnership models.Partnership
	if err := db.Preload("CreatedBy").First(&partnership, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("partnership not found")
		}
		return nil, err
	}
	return &partnership, nil
}

// ListPartnerships returns a list of partnerships
func (s *PartnershipService) ListPartnerships(db *gorm.DB, status string) ([]models.Partnership, error) {
	var partnerships []models.Partnership
	query := db.Model(&models.Partnership{}).Preload("CreatedBy")
	if status != "" {
		query = query.Where("status = ?", status)
	}
	if err := query.Find(&partnerships).Error; err != nil {
		return nil, err
	}
	return partnerships, nil
}

// UpdatePartnership updates partnership details
func (s *PartnershipService) UpdatePartnership(db *gorm.DB, id uuid.UUID, updates map[string]interface{}) error {
	delete(updates, "id")
	delete(updates, "created_at")
	if err := db.Model(&models.Partnership{}).Where("id = ?", id).Updates(updates).Error; err != nil {
		return err
	}
	return nil
}

// DeletePartnership removes a partnership
func (s *PartnershipService) DeletePartnership(db *gorm.DB, id uuid.UUID) error {
	if err := db.Delete(&models.Partnership{}, id).Error; err != nil {
		return err
	}
	return nil
}

// ApprovePartnership marks a partnership as active
func (s *PartnershipService) ApprovePartnership(db *gorm.DB, id uuid.UUID) error {
	if err := db.Model(&models.Partnership{}).Where("id = ?", id).Update("status", "active").Error; err != nil {
		return err
	}
	return nil
}

// SubscribeUser subscribes a user to a partnership
func (s *PartnershipService) SubscribeUser(db *gorm.DB, userID, partnershipID uuid.UUID) error {
	// Check if partnership exists and is subscribable
	var p models.Partnership
	if err := db.First(&p, partnershipID).Error; err != nil {
		return errors.New("partnership not found")
	}
	if !p.IsSubscribable || p.Status != "active" {
		return errors.New("partnership is not available for subscription")
	}

	// Check if already subscribed
	var count int64
	db.Model(&models.TeacherSubscription{}).Where("teacher_id = ? AND partnership_id = ?", userID, partnershipID).Count(&count)
	if count > 0 {
		return errors.New("already subscribed to this partnership")
	}

	sub := models.TeacherSubscription{
		TeacherID:     userID,
		PartnershipID: partnershipID,
		Status:        "active",
		SubscribedAt:  time.Now(),
	}

	if err := db.Create(&sub).Error; err != nil {
		return err
	}
	return nil
}

// UnsubscribeUser removes a user subscription
func (s *PartnershipService) UnsubscribeUser(db *gorm.DB, userID, partnershipID uuid.UUID) error {
	if err := db.Where("teacher_id = ? AND partnership_id = ?", userID, partnershipID).Delete(&models.TeacherSubscription{}).Error; err != nil {
		return err
	}
	return nil
}

// GetUserSubscriptions fetches all partnerships a user is subscribed to
func (s *PartnershipService) GetUserSubscriptions(db *gorm.DB, userID uuid.UUID) ([]models.Partnership, error) {
	var partnerships []models.Partnership
	err := db.Table("partnerships").
		Joins("JOIN teacher_subscriptions ON teacher_subscriptions.partnership_id = partnerships.id").
		Where("teacher_subscriptions.teacher_id = ? AND teacher_subscriptions.deleted_at IS NULL", userID).
		Find(&partnerships).Error
	return partnerships, err
}
