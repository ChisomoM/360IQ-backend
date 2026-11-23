package auth

import (
	"backend/models"
	"time"

	"github.com/google/uuid"
)

// ===== Unexported Domain Models =====

// claims represents JWT claims
type claims struct {
	UserID    uuid.UUID
	Email     string
	RoleSlug  string
	TenantID  string
	ExpiresAt time.Time
}

// ===== Exported DTOs =====

// LoginRequest is the request DTO for user login.
type LoginRequest struct {
	Email string `json:"email"`
	// Identifier is accepted as an alias for Email (the frontend sends it).
	Identifier string `json:"identifier"`
	Password   string `json:"password" validate:"required"`
}

// LoginResponse contains JWT token and user info.
type LoginResponse struct {
	Token     string    `json:"token"`
	UserID    uuid.UUID `json:"user_id"`
	Email     string    `json:"email"`
	FullName  string    `json:"full_name"`
	RoleSlug  string    `json:"role_slug"`
	ExpiresAt time.Time `json:"expires_at"`

	// User is the full user record (with role and permissions) that the frontend reads.
	User *models.User `json:"user"`
}

// RegisterRequest is the request DTO for user registration.
type RegisterRequest struct {
	Email     string `json:"email" validate:"required,email"`
	Password  string `json:"password" validate:"required,min=8"`
	FirstName string `json:"first_name" validate:"required"`
	LastName  string `json:"last_name" validate:"required"`
	TenantID  string `json:"tenant_id" validate:"required"`
}

// PasswordResetRequest is the request DTO for password reset.
type PasswordResetRequest struct {
	Token       string `json:"token" validate:"required"`
	NewPassword string `json:"new_password" validate:"required,min=8"`
}

// RefreshTokenRequest is the request DTO for token refresh.
type RefreshTokenRequest struct {
	Token string `json:"token" validate:"required"`
}

// Claims represents decoded JWT claims.
type Claims struct {
	UserID    uuid.UUID
	Email     string
	RoleSlug  string
	TenantID  string
	ExpiresAt time.Time
}
