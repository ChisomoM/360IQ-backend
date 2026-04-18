package services

import (
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"backend/models"
)

// type MakerCheckerService struct{}

// func NewMakerCheckerService() *MakerCheckerService {
// 	return &MakerCheckerService{}
// }

// CreateRule creates a new maker-checker rule from a fully-bound model.
func (s *MakerCheckerService) CreateRule(db *gorm.DB, rule *models.MakerCheckerRule) error {
	if rule.ActionCode == "" {
		return errors.New("action_code cannot be empty")
	}
	if rule.RequiredApprovals < 1 || rule.RequiredApprovals > 5 {
		return errors.New("required_approvals must be between 1 and 5")
	}
	return db.Create(rule).Error
}

// GetRules retrieves rules with optional filters (is_active, action_code).
func (s *MakerCheckerService) GetRules(db *gorm.DB, filters map[string]interface{}) ([]models.MakerCheckerRule, error) {
	var rules []models.MakerCheckerRule
	q := db.Order("created_at DESC")
	if v, ok := filters["is_active"]; ok {
		q = q.Where("is_active = ?", v)
	}
	if v, ok := filters["action_code"]; ok {
		q = q.Where("action_code = ?", v)
	}
	return rules, q.Find(&rules).Error
}

// GetRuleByID retrieves a specific rule by ID.
func (s *MakerCheckerService) GetRuleByID(db *gorm.DB, ruleID uuid.UUID) (*models.MakerCheckerRule, error) {
	var rule models.MakerCheckerRule
	if err := db.Where("id = ?", ruleID).First(&rule).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("rule not found")
		}
		return nil, fmt.Errorf("failed to retrieve rule: %w", err)
	}
	return &rule, nil
}

// UpdateRule applies a map of updates to an existing rule.
func (s *MakerCheckerService) UpdateRule(db *gorm.DB, ruleID uuid.UUID, updates map[string]interface{}) error {
	if ra, ok := updates["required_approvals"].(float64); ok {
		if int(ra) < 1 || int(ra) > 5 {
			return errors.New("required_approvals must be between 1 and 5")
		}
	}
	return db.Model(&models.MakerCheckerRule{}).Where("id = ?", ruleID).Updates(updates).Error
}

// ToggleRule flips the is_active flag on a rule.
func (s *MakerCheckerService) ToggleRule(db *gorm.DB, ruleID uuid.UUID) error {
	var rule models.MakerCheckerRule
	if err := db.First(&rule, ruleID).Error; err != nil {
		return err
	}
	return db.Model(&models.MakerCheckerRule{}).Where("id = ?", ruleID).Update("is_active", !rule.IsActive).Error
}

// DeleteRule soft-deletes a maker-checker rule.
func (s *MakerCheckerService) DeleteRule(db *gorm.DB, ruleID uuid.UUID) error {
	return db.Delete(&models.MakerCheckerRule{}, "id = ?", ruleID).Error
}

// CreateRequest creates a new maker-checker request from a fully-bound model.
func (s *MakerCheckerService) CreateRequest(db *gorm.DB, req *models.MakerCheckerRequest) error {
	// Verify an active rule exists for this action.
	var count int64
	db.Model(&models.MakerCheckerRule{}).Where("action_code = ? AND is_active = ?", req.ActionCode, true).Count(&count)
	if count == 0 {
		return errors.New("no active maker-checker rule found for this action")
	}
	req.Status = models.MCRequestPending
	return db.Create(req).Error
}

// GetRequests retrieves requests with optional filters (status, action_code).
func (s *MakerCheckerService) GetRequests(db *gorm.DB, filters map[string]interface{}) ([]models.MakerCheckerRequest, error) {
	var requests []models.MakerCheckerRequest
	q := db.Preload("Approvals").Order("created_at DESC")
	if v, ok := filters["status"]; ok {
		q = q.Where("status = ?", v)
	}
	if v, ok := filters["action_code"]; ok {
		q = q.Where("action_code = ?", v)
	}
	return requests, q.Find(&requests).Error
}

// GetRequestByID retrieves a specific request by ID.
func (s *MakerCheckerService) GetRequestByID(db *gorm.DB, requestID uuid.UUID) (*models.MakerCheckerRequest, error) {
	var req models.MakerCheckerRequest
	err := db.Preload("Approvals").Where("id = ?", requestID).First(&req).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("request not found")
		}
		return nil, fmt.Errorf("failed to retrieve request: %w", err)
	}
	return &req, nil
}

// ApproveRequest records an approval and auto-approves the request when the threshold is met.
func (s *MakerCheckerService) ApproveRequest(db *gorm.DB, requestID, approverUserID uuid.UUID, comment string) error {
	req, err := s.GetRequestByID(db, requestID)
	if err != nil {
		return err
	}
	if req.Status != models.MCRequestPending {
		return errors.New("request is not pending approval")
	}
	if req.InitiatorUserID == approverUserID {
		return errors.New("initiator cannot approve their own request")
	}
	var existing models.MakerCheckerApproval
	if err := db.Where("request_id = ? AND approver_user_id = ?", requestID, approverUserID).First(&existing).Error; err == nil {
		return errors.New("you have already responded to this request")
	}

	approval := models.MakerCheckerApproval{
		RequestID:      requestID,
		ApproverUserID: approverUserID,
		Approved:       true,
		Comment:        comment,
	}
	if err := db.Create(&approval).Error; err != nil {
		return fmt.Errorf("failed to record approval: %w", err)
	}

	// Promote to approved when threshold is met.
	var approvalCount int64
	db.Model(&models.MakerCheckerApproval{}).Where("request_id = ? AND approved = ?", requestID, true).Count(&approvalCount)

	var rule models.MakerCheckerRule
	if err := db.Where("action_code = ? AND is_active = ?", req.ActionCode, true).First(&rule).Error; err == nil {
		if int(approvalCount) >= rule.RequiredApprovals {
			db.Model(req).Update("status", models.MCRequestApproved)
		}
	}

	return nil
}

// RejectRequest records a rejection and immediately closes the request.
func (s *MakerCheckerService) RejectRequest(db *gorm.DB, requestID, approverUserID uuid.UUID, comment string) error {
	req, err := s.GetRequestByID(db, requestID)
	if err != nil {
		return err
	}
	if req.Status != models.MCRequestPending {
		return errors.New("request is not pending")
	}
	if req.InitiatorUserID == approverUserID {
		return errors.New("initiator cannot reject their own request")
	}
	var existing models.MakerCheckerApproval
	if err := db.Where("request_id = ? AND approver_user_id = ?", requestID, approverUserID).First(&existing).Error; err == nil {
		return errors.New("you have already responded to this request")
	}

	approval := models.MakerCheckerApproval{
		RequestID:      requestID,
		ApproverUserID: approverUserID,
		Approved:       false,
		Comment:        comment,
	}
	if err := db.Create(&approval).Error; err != nil {
		return fmt.Errorf("failed to record rejection: %w", err)
	}

	return db.Model(req).Update("status", models.MCRequestRejected).Error
}

// ExecuteRequest marks an approved request as executed.
func (s *MakerCheckerService) ExecuteRequest(db *gorm.DB, requestID uuid.UUID) error {
	req, err := s.GetRequestByID(db, requestID)
	if err != nil {
		return err
	}
	if req.Status != models.MCRequestApproved {
		return errors.New("request must be approved before execution")
	}
	now := time.Now()
	return db.Model(req).Updates(map[string]interface{}{
		"status":      models.MCRequestExecuted,
		"executed_at": &now,
	}).Error
}

type MakerCheckerService struct{}

func NewMakerCheckerService() *MakerCheckerService {
	return &MakerCheckerService{}
}

// CheckRequiresApproval checks if an action requires maker-checker approval
func (s *MakerCheckerService) CheckRequiresApproval(db *gorm.DB, actionCode string) (*models.MakerCheckerRule, error) {
	var rule models.MakerCheckerRule
	err := db.Where("action_code = ? AND is_active = ?", actionCode, true).First(&rule).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil // No rule found means no approval required
		}
		return nil, fmt.Errorf("failed to check approval requirement: %w", err)
	}
	return &rule, nil
}
