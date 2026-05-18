package departments

import (
	"backend/handlers"

	"github.com/labstack/echo/v4"
)

// Handler defines the departments module interface
type Handler interface {
	CreateDepartment(c echo.Context) error
	ListDepartments(c echo.Context) error
	GetDepartment(c echo.Context) error
	UpdateDepartment(c echo.Context) error
	DeleteDepartment(c echo.Context) error
	GetDepartmentUsers(c echo.Context) error
	GetDepartmentStatistics(c echo.Context) error
	GetDepartmentDocuments(c echo.Context) error
	AssignUsers(c echo.Context) error
	RemoveUser(c echo.Context) error
	ToggleHead(c echo.Context) error
	UpdateUserPermissions(c echo.Context) error
	SearchUsers(c echo.Context) error
}

// NewHandler creates a new departments handler wrapping the legacy handler
func NewHandler(legacy *handlers.DepartmentHandler) Handler {
	return &handler{legacy: legacy}
}
