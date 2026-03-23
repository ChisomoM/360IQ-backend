package services

import (
	"backend/models"
	"backend/utils"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

type UserService struct {
	approvalService *ApprovalService
}

func NewUserService(approvalService *ApprovalService) *UserService {
	return &UserService{
		approvalService: approvalService,
	}
}

// GetUserByID fetches a user with relations by ID
func (s *UserService) GetUserByID(db *gorm.DB, userID uuid.UUID) (*models.User, error) {
	var user models.User
	if err := db.Preload("Role.Permissions").First(&user, userID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("user not found")
		}
		return nil, err
	}
	// Secure password hash
	user.PasswordHash = ""
	return &user, nil
}

// UpdateUserStatus toggles the IsActive status of a user
func (s *UserService) UpdateUserStatus(db *gorm.DB, userID uuid.UUID, isActive bool) error {
	if err := db.Model(&models.User{}).Where("id = ?", userID).Update("is_active", isActive).Error; err != nil {
		return err
	}
	return nil
}

// ApproveUser marks a user as verified and active (and restores if previously rejected)
func (s *UserService) ApproveUser(db *gorm.DB, userID uuid.UUID) error {
	updates := map[string]interface{}{
		"is_verified": true,
		"is_active":   true,
		"deleted_at":  nil,
	}
	if err := db.Unscoped().Model(&models.User{}).Where("id = ?", userID).Updates(updates).Error; err != nil {
		return err
	}
	return nil
}

// UpdateProfile updates user profile information
func (s *UserService) UpdateProfile(db *gorm.DB, userID uuid.UUID, updates map[string]interface{}) error {
	// Protected fields that cannot be updated via this method
	delete(updates, "id")
	delete(updates, "password_hash")
	delete(updates, "role_id")
	delete(updates, "email") // Email updates should likely go through a separate verification flow

	if err := db.Model(&models.User{}).Where("id = ?", userID).Updates(updates).Error; err != nil {
		return err
	}
	return nil
}

// BulkUpdateStatus updates the status for multiple users
func (s *UserService) BulkUpdateStatus(db *gorm.DB, userIDs []uuid.UUID, isActive bool) error {
	if err := db.Model(&models.User{}).Where("id IN ?", userIDs).Update("is_active", isActive).Error; err != nil {
		return err
	}
	return nil
}

// AssignRegions creates an approval request for updating regions
func (s *UserService) AssignRegions(db *gorm.DB, userID uuid.UUID, regions []string, requesterID uuid.UUID) error {
	// Create Approval Request
	approval := models.ApprovalRequest{
		Type:         "REGION_ASSIGNMENT",
		Status:       "pending",
		ResourceType: "users",
		ResourceID:   userID,
		ApproverRole: "admin",
		Priority:     "medium",
		RequesterID:  requesterID,
		Comments:     fmt.Sprintf("Requested regions: %v", regions),
	}

	// Note: In a real app, we might store the "Pending Regions" somewhere
	// or serialize them into the ApprovalRequest.Comments or Metadata.
	// For now, we'll use the comments for visibility.

	return s.approvalService.CreateRequest(db, &approval)
}

// ListUsers returns users filtered by regional scope of the actor
func (s *UserService) ListUsers(db *gorm.DB, actor *models.User, filters map[string]interface{}, offset, limit int) ([]models.User, int64, error) {
	var users []models.User
	var total int64

	query := db.Model(&models.User{}).Preload("Role")
	query = ApplyRegionalFilter(query, actor)

	// Apply other filters
	if status, ok := filters["status"].(string); ok && status != "" {
		if status == "active" {
			query = query.Where("is_active = ?", true)
		} else if status == "inactive" {
			query = query.Where("is_active = ?", false)
		} else if status == "pending" {
			query = query.Where("is_active = ? AND is_verified = ?", false, false)
		}
	}

	if search, ok := filters["search"].(string); ok && search != "" {
		searchLike := "%" + search + "%"
		query = query.Where("first_name ILIKE ? OR last_name ILIKE ? OR email ILIKE ? OR nrc ILIKE ?", searchLike, searchLike, searchLike, searchLike)
	}

	query.Count(&total)
	err := query.Offset(offset).Limit(limit).Order("created_at desc").Find(&users).Error

	return users, total, err
}

// CreateUser creates a new user directly (Admin function)
func (s *UserService) CreateUser(db *gorm.DB, user *models.User, password string, regions []string) error {
	if user.RoleID == uuid.Nil {
		return errors.New("role_id is required")
	}

	var roleCount int64
	db.Model(&models.Role{}).Where("id = ?", user.RoleID).Count(&roleCount)
	if roleCount == 0 {
		return errors.New("invalid role_id: role does not exist")
	}

	// Check if user already exists
	var count int64
	db.Model(&models.User{}).Where("email = ?", user.Email).Count(&count)
	if count > 0 {
		return errors.New("user already exists")
	}

	// Hash Password
	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	user.PasswordHash = string(hashedPassword)

	// Generate Referral Code
	for {
		user.MyReferralCode = utils.GenerateReferralCode()
		var exists int64
		db.Model(&models.User{}).Where("my_referral_code = ?", user.MyReferralCode).Count(&exists)
		if exists == 0 {
			break
		}
	}

	// Handle Regions
	if len(regions) > 0 {
		regionJSON, _ := json.Marshal(regions)
		user.AssignedRegions = string(regionJSON)
	} else {
		user.AssignedRegions = "[]"
	}

	user.IsActive = true
	user.IsVerified = true

	return db.Create(user).Error
}
