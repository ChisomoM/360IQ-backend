package users

import (
	"backend/global"
	"backend/models"
	"errors"
	"math"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

// service is the unexported users service implementation.
type service struct {
	app *global.App
}

// Compile-time interface check
var _ Service = (*service)(nil)

// GetUserByID fetches a user by ID and returns as DTO.
func (s *service) GetUserByID(db *gorm.DB, userID uuid.UUID) (*UserDTO, error) {
	var user models.User
	if err := db.Model(&models.User{}).
		Preload("Department").
		First(&user, userID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("user not found")
		}
		return nil, err
	}

	return modelToDTO(&user), nil
}

// GetUserByEmail fetches a user by email and returns as DTO.
func (s *service) GetUserByEmail(db *gorm.DB, email string) (*UserDTO, error) {
	var user models.User
	if err := db.Model(&models.User{}).
		Preload("Department").
		Where("email = ?", email).
		First(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("user not found")
		}
		return nil, err
	}

	return modelToDTO(&user), nil
}

// CreateUser creates a new user with password hashing.
func (s *service) CreateUser(db *gorm.DB, req *CreateUserRequest) (*UserDTO, error) {
	// Hash password
	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		return nil, err
	}

	newUser := &models.User{
		Email:        req.Email,
		PasswordHash: string(hashedPassword),
		FirstName:    req.FirstName,
		LastName:     req.LastName,
		RoleSlug:     req.RoleSlug,
		AccountType:  models.AccountType(req.AccountType),
		DepartmentID: req.DepartmentID,
		IsActive:     true,
		IsVerified:   false,
	}

	if err := db.Create(newUser).Error; err != nil {
		return nil, err
	}

	return modelToDTO(newUser), nil
}

// UpdateUser updates user information (excluding password and role).
func (s *service) UpdateUser(db *gorm.DB, userID uuid.UUID, req *UpdateUserRequest) (*UserDTO, error) {
	updates := map[string]interface{}{}

	if req.FirstName != "" {
		updates["first_name"] = req.FirstName
	}
	if req.LastName != "" {
		updates["last_name"] = req.LastName
	}
	if req.DepartmentID != nil {
		updates["department_id"] = req.DepartmentID
	}

	if len(updates) == 0 {
		// No updates provided, fetch current state
		return s.GetUserByID(db, userID)
	}

	if err := db.Model(&models.User{}).Where("id = ?", userID).Updates(updates).Error; err != nil {
		return nil, err
	}

	return s.GetUserByID(db, userID)
}

// UpdateUserStatus changes user active/verified status.
func (s *service) UpdateUserStatus(db *gorm.DB, userID uuid.UUID, req *UpdateUserStatusRequest) (*UserDTO, error) {
	updates := map[string]interface{}{}

	if req.IsActive != nil {
		updates["is_active"] = *req.IsActive
	}
	if req.IsVerified != nil {
		updates["is_verified"] = *req.IsVerified
	}

	if len(updates) == 0 {
		return s.GetUserByID(db, userID)
	}

	if err := db.Model(&models.User{}).Where("id = ?", userID).Updates(updates).Error; err != nil {
		return nil, err
	}

	return s.GetUserByID(db, userID)
}

// ListUsers returns a paginated list of users with optional filters.
func (s *service) ListUsers(db *gorm.DB, page, limit int, filters map[string]interface{}) (*UserListDTO, error) {
	if page < 1 {
		page = 1
	}
	if limit < 1 || limit > 100 {
		limit = 20
	}

	query := db.Model(&models.User{})

	// Apply filters
	if roleSlug, ok := filters["role_slug"].(string); ok && roleSlug != "" {
		query = query.Where("role_slug = ?", roleSlug)
	}
	if isActive, ok := filters["is_active"].(bool); ok {
		query = query.Where("is_active = ?", isActive)
	}
	if email, ok := filters["email"].(string); ok && email != "" {
		query = query.Where("email ILIKE ?", "%"+email+"%")
	}
	if deptID, ok := filters["department_id"].(uuid.UUID); ok && deptID != uuid.Nil {
		query = query.Where("department_id = ?", deptID)
	}

	// Count total
	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, err
	}

	// Fetch paginated users
	var users []models.User
	offset := (page - 1) * limit
	if err := query.
		Preload("Department").
		Order("created_at DESC").
		Offset(offset).
		Limit(limit).
		Find(&users).Error; err != nil {
		return nil, err
	}

	// Convert to DTOs
	dtos := make([]*UserDTO, len(users))
	for i, u := range users {
		dtos[i] = modelToDTO(&u)
	}

	totalPages := int(math.Ceil(float64(total) / float64(limit)))

	return &UserListDTO{
		Users:      dtos,
		Total:      total,
		Page:       page,
		Limit:      limit,
		TotalPages: totalPages,
	}, nil
}

// DeleteUser soft-deletes a user.
func (s *service) DeleteUser(db *gorm.DB, userID uuid.UUID) error {
	if err := db.Model(&models.User{}).Where("id = ?", userID).Delete(&models.User{}).Error; err != nil {
		return err
	}
	return nil
}

// ── Helper Functions ──────────────────────────────────────────────────────

// modelToDTO converts a User model to UserDTO.
func modelToDTO(u *models.User) *UserDTO {
	deptName := ""
	if u.Department != nil {
		deptName = u.Department.Name
	}
	return &UserDTO{
		ID:             u.ID,
		Email:          u.Email,
		FirstName:      u.FirstName,
		LastName:       u.LastName,
		RoleSlug:       u.RoleSlug,
		AccountType:    string(u.AccountType),
		TenantID:       u.TenantID,
		DepartmentID:   u.DepartmentID,
		DepartmentName: deptName,
		IsActive:       u.IsActive,
		IsVerified:     u.IsVerified,
		CreatedAt:      u.CreatedAt,
		UpdatedAt:      u.UpdatedAt,
	}
}
