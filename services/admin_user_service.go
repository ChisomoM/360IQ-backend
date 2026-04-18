package services

import (
	"backend/models"
	"errors"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

type AdminUserService struct {
	rbacService *RBACService
}

func NewAdminUserService(rbacService *RBACService) *AdminUserService {
	return &AdminUserService{
		rbacService: rbacService,
	}
}

// CreateUser creates new user with role assignment
func (s *AdminUserService) CreateUser(db *gorm.DB, user *models.User, password string) error {
	// Validate role slug
	if user.RoleSlug != "super_admin" && user.RoleSlug != "admin" && user.RoleSlug != "user" {
		return errors.New("invalid role_slug: must be super_admin, admin, or user")
	}

	// Hash password
	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	user.PasswordHash = string(hashedPassword)

	// Verify role slug is valid (optional - for validation only)
	var role models.Role
	if err := db.Where("slug = ? AND is_system = ?", user.RoleSlug, true).First(&role).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return errors.New("role not found for slug: " + user.RoleSlug)
		}
		return err
	}

	return db.Create(user).Error
}

// UpdateUser updates user fields (excluding password change, use ChangePassword for that)
func (s *AdminUserService) UpdateUser(db *gorm.DB, userID uuid.UUID, updates map[string]interface{}) error {
	// Prevent direct password hash changes via updates
	delete(updates, "password_hash")
	delete(updates, "password")

	return db.Model(&models.User{}).Where("id = ?", userID).Updates(updates).Error
}

// UpdateUserRole changes user role slug with privilege escalation check
func (s *AdminUserService) UpdateUserRole(db *gorm.DB, userID uuid.UUID, newRoleSlug string, actorUserID uuid.UUID) error {
	// Validate new role slug
	if newRoleSlug != "super_admin" && newRoleSlug != "admin" && newRoleSlug != "user" {
		return errors.New("invalid role_slug: must be super_admin, admin, or user")
	}

	// Prevent non-super_admin from creating super_admin users
	if newRoleSlug == "super_admin" {
		isSuperAdmin, err := s.rbacService.CheckSuperAdmin(db, actorUserID)
		if err != nil {
			return err
		}
		if !isSuperAdmin {
			return errors.New("forbidden: only super_admin can assign super_admin role")
		}
	}

	// Fetch new role by slug
	var role models.Role
	if err := db.Where("slug = ? AND is_system = ?", newRoleSlug, true).First(&role).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return errors.New("role not found for slug: " + newRoleSlug)
		}
		return err
	}

	// Update user role
	return db.Model(&models.User{}).Where("id = ?", userID).Updates(map[string]interface{}{
		"role_slug": newRoleSlug,
		"role_id":   role.ID,
	}).Error
}

// DeleteUser soft deletes user
func (s *AdminUserService) DeleteUser(db *gorm.DB, userID uuid.UUID) error {
	return db.Delete(&models.User{}, userID).Error
}

// GetUserByID fetches user with role and permissions
func (s *AdminUserService) GetUserByID(db *gorm.DB, userID uuid.UUID) (*models.User, error) {
	var user models.User
	err := db.Preload("Role.Permissions").
		Preload("PermissionOverrides.Permission").
		Preload("Department").
		Preload("Departments").
		First(&user, userID).Error
	if err != nil {
		return nil, err
	}
	return &user, nil
}

// ListUsers fetches users with pagination
func (s *AdminUserService) ListUsers(db *gorm.DB, page int, limit int, filters map[string]interface{}) ([]models.User, int64, error) {
	var users []models.User
	var total int64

	query := db.Model(&models.User{}).Preload("Department")

	// Apply filters
	if roleSlug, ok := filters["role_slug"].(string); ok {
		query = query.Where("role_slug = ?", roleSlug)
	}
	if isActive, ok := filters["is_active"].(bool); ok {
		query = query.Where("is_active = ?", isActive)
	}
	if email, ok := filters["email"].(string); ok {
		query = query.Where("email ILIKE ?", "%"+email+"%")
	}

	// Get total count
	if err := query.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	// Paginate
	offset := (page - 1) * limit
	if err := query.Offset(offset).Limit(limit).Order("created_at DESC").Find(&users).Error; err != nil {
		return nil, 0, err
	}

	return users, total, nil
}

// ChangePassword changes user password
func (s *AdminUserService) ChangePassword(db *gorm.DB, userID uuid.UUID, newPassword string) error {
	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(newPassword), bcrypt.DefaultCost)
	if err != nil {
		return err
	}

	return db.Model(&models.User{}).Where("id = ?", userID).Update("password_hash", string(hashedPassword)).Error
}

// ToggleUserStatus toggles is_active field
func (s *AdminUserService) ToggleUserStatus(db *gorm.DB, userID uuid.UUID) error {
	var user models.User
	if err := db.First(&user, userID).Error; err != nil {
		return err
	}

	user.IsActive = !user.IsActive
	return db.Save(&user).Error
}
