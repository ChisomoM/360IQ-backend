package admin

import (
	"backend/handlers"

	"github.com/labstack/echo/v4"
)

// Handler defines the admin module interface
type Handler interface {
	CreateUser(c echo.Context) error
	ListUsers(c echo.Context) error
	GetUserByID(c echo.Context) error
	UpdateUser(c echo.Context) error
	UpdateUserRole(c echo.Context) error
	DeleteUser(c echo.Context) error
	ChangePassword(c echo.Context) error
	ToggleUserStatus(c echo.Context) error
}

// NewHandler creates a new admin handler wrapping the legacy handler
func NewHandler(legacy *handlers.AdminUserHandler) Handler {
	return &handler{legacy: legacy}
}
