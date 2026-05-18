package users

import (
	"time"

	"github.com/google/uuid"
)

// ===== Unexported Domain Models =====

// user represents the internal user domain model
type user struct {
	ID           uuid.UUID
	Email        string
	PasswordHash string
	FirstName    string
	LastName     string
	RoleSlug     string
	AccountType  string
	TenantID     string
	DepartmentID *uuid.UUID
	IsActive     bool
	IsVerified   bool
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// ===== Exported DTOs =====

// UserDTO represents a user in external contexts (API responses, exports).
// This DTO wraps in the standard response format.
type UserDTO struct {
	ID             uuid.UUID  `json:"id"`
	Email          string     `json:"email"`
	FirstName      string     `json:"first_name"`
	LastName       string     `json:"last_name"`
	RoleSlug       string     `json:"role_slug"`
	AccountType    string     `json:"account_type"`
	TenantID       string     `json:"tenant_id"`
	DepartmentID   *uuid.UUID `json:"department_id,omitempty"`
	DepartmentName string     `json:"department_name,omitempty"`
	IsActive       bool       `json:"is_active"`
	IsVerified     bool       `json:"is_verified"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

// CreateUserRequest is the request DTO for creating a new user.
type CreateUserRequest struct {
	Email        string     `json:"email" validate:"required,email"`
	Password     string     `json:"password" validate:"required,min=8"`
	FirstName    string     `json:"first_name" validate:"required"`
	LastName     string     `json:"last_name" validate:"required"`
	RoleSlug     string     `json:"role_slug" validate:"required"`
	AccountType  string     `json:"account_type"`
	DepartmentID *uuid.UUID `json:"department_id,omitempty"`
}

// UpdateUserRequest is the request DTO for updating user information.
type UpdateUserRequest struct {
	FirstName    string     `json:"first_name,omitempty"`
	LastName     string     `json:"last_name,omitempty"`
	DepartmentID *uuid.UUID `json:"department_id,omitempty"`
}

// UpdateUserStatusRequest is the request DTO for changing user active/verified status.
type UpdateUserStatusRequest struct {
	IsActive   *bool `json:"is_active,omitempty"`
	IsVerified *bool `json:"is_verified,omitempty"`
}

// UserListDTO represents a paginated list of users.
type UserListDTO struct {
	Users      []*UserDTO `json:"users"`
	Total      int64      `json:"total"`
	Page       int        `json:"page"`
	Limit      int        `json:"limit"`
	TotalPages int        `json:"total_pages"`
}
