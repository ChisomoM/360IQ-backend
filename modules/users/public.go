package users

import (
	"backend/global"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

// Service defines user management operations.
type Service interface {
	// GetUserByID fetches a user by ID
	GetUserByID(db *gorm.DB, userID uuid.UUID) (*UserDTO, error)

	// GetUserByEmail fetches a user by email
	GetUserByEmail(db *gorm.DB, email string) (*UserDTO, error)

	// CreateUser creates a new user
	CreateUser(db *gorm.DB, req *CreateUserRequest) (*UserDTO, error)

	// UpdateUser updates user information
	UpdateUser(db *gorm.DB, userID uuid.UUID, req *UpdateUserRequest) (*UserDTO, error)

	// UpdateUserStatus changes user active/verified status
	UpdateUserStatus(db *gorm.DB, userID uuid.UUID, req *UpdateUserStatusRequest) (*UserDTO, error)

	// ListUsers returns a paginated list of users
	ListUsers(db *gorm.DB, page, limit int, filters map[string]interface{}) (*UserListDTO, error)

	// DeleteUser soft-deletes a user
	DeleteUser(db *gorm.DB, userID uuid.UUID) error
}

// Handler defines HTTP handlers for user endpoints.
type Handler interface {
	// GetUser handles GET /api/v1/users/:id
	GetUser(c echo.Context) error

	// ListUsers handles GET /api/v1/admin/users
	ListUsers(c echo.Context) error

	// CreateUser handles POST /api/v1/admin/users
	CreateUser(c echo.Context) error

	// UpdateUser handles PUT /api/v1/users/:id
	UpdateUser(c echo.Context) error

	// UpdateUserStatus handles PATCH /api/v1/admin/users/:id/status
	UpdateUserStatus(c echo.Context) error

	// DeleteUser handles DELETE /api/v1/admin/users/:id
	DeleteUser(c echo.Context) error

	// GetProfile handles GET /api/v1/profile
	GetProfile(c echo.Context) error

	// UpdateProfile handles PUT /api/v1/profile
	UpdateProfile(c echo.Context) error
}

// NewService creates a new users service.
// The service receives App for access to infrastructure (config, logger, email, upload).
func NewService(app *global.App) Service {
	return &service{app: app}
}

// NewHandler creates a new users handler.
func NewHandler(svc Service) Handler {
	return &handler{service: svc}
}
