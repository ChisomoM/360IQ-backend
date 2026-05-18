package rbac

import (
	"backend/global"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

// PermissionChecker is used by middleware to check permissions.
// This is the core interface exported for cross-module use (by auth middleware).
type PermissionChecker interface {
	// CheckPermission verifies if a user has a specific permission
	CheckPermission(db *gorm.DB, userID uuid.UUID, permissionCode string) (bool, error)

	// CheckSuperAdmin verifies if a user is a super admin
	CheckSuperAdmin(db *gorm.DB, userID uuid.UUID) (bool, error)

	// GetUserPermissions returns all permission codes for a user
	GetUserPermissions(db *gorm.DB, userID uuid.UUID) ([]string, error)
}

// Service extends PermissionChecker with additional RBAC operations.
type Service interface {
	PermissionChecker

	// Role operations
	CreateRole(db *gorm.DB, req *CreateRoleRequest) (*RoleDTO, error)
	UpdateRole(db *gorm.DB, slug string, req *UpdateRoleRequest) (*RoleDTO, error)
	GetRole(db *gorm.DB, slug string) (*RoleDTO, error)
	ListRoles(db *gorm.DB) ([]*RoleDTO, error)
	DeleteRole(db *gorm.DB, slug string) error

	// Permission operations
	CreatePermission(db *gorm.DB, code, name, description string) (*PermissionDTO, error)
	GetPermissions(db *gorm.DB) ([]*PermissionDTO, error)
	GetPermissionsByRole(db *gorm.DB, roleSlug string) ([]*PermissionDTO, error)

	// Role-Permission assignments
	AssignPermissionsToRole(db *gorm.DB, roleSlug string, permissionCodes []string) error
	RemovePermissionsFromRole(db *gorm.DB, roleSlug string, permissionCodes []string) error
}

// Handler defines HTTP handlers for RBAC endpoints.
type Handler interface {
	// Roles
	GetRoles(c echo.Context) error
	CreateRole(c echo.Context) error
	UpdateRole(c echo.Context) error
	DeleteRole(c echo.Context) error

	// Permissions
	GetPermissions(c echo.Context) error
	GetPermissionsByRole(c echo.Context) error

	// Role-Permission assignments
	AssignPermissionsToRole(c echo.Context) error
	RemovePermissionsFromRole(c echo.Context) error

	// Permission checks
	CheckPermission(c echo.Context) error
}

// NewService creates a new RBAC service.
func NewService(app *global.App) Service {
	return &service{app: app}
}

// NewHandler creates a new RBAC handler.
func NewHandler(svc Service) Handler {
	return &handler{service: svc}
}
