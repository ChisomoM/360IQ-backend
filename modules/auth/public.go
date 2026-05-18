package auth

import (
	"backend/global"

	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

// Service defines authentication operations.
type Service interface {
	// Login authenticates user and returns JWT token
	Login(db *gorm.DB, req *LoginRequest) (*LoginResponse, error)

	// Register creates a new user account
	Register(db *gorm.DB, req *RegisterRequest) error

	// ValidateToken verifies and decodes JWT token
	ValidateToken(token string) (*Claims, error)

	// RefreshToken generates a new token
	RefreshToken(db *gorm.DB, oldToken string) (*LoginResponse, error)

	// RequestPasswordReset initiates password reset workflow
	RequestPasswordReset(db *gorm.DB, email string) error

	// ResetPassword completes password reset with token
	ResetPassword(db *gorm.DB, req *PasswordResetRequest) error
}

// Handler defines HTTP handlers for authentication endpoints.
type Handler interface {
	// Login handles POST /api/v1/auth/login
	Login(c echo.Context) error

	// Register handles POST /api/v1/auth/register
	Register(c echo.Context) error

	// RefreshToken handles POST /api/v1/auth/refresh-token
	RefreshToken(c echo.Context) error

	// RequestPasswordReset handles POST /api/v1/auth/forgot-password
	RequestPasswordReset(c echo.Context) error

	// ResetPassword handles POST /api/v1/auth/reset-password
	ResetPassword(c echo.Context) error

	// Verify handles POST /api/v1/auth/verify (for email verification)
	Verify(c echo.Context) error

	// Me handles GET /api/v1/auth/me — returns current user's profile (protected)
	Me(c echo.Context) error
}

// NewService creates a new auth service.
// The service receives App for access to infrastructure (config, logger, email, upload).
func NewService(app *global.App) Service {
	return &service{app: app}
}

// NewHandler creates a new auth handler.
func NewHandler(svc Service) Handler {
	return &handler{service: svc}
}
