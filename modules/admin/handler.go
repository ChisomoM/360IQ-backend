package admin

import (
	"backend/handlers"

	"github.com/labstack/echo/v4"
)

type handler struct {
	legacy *handlers.AdminUserHandler
}

var _ Handler = (*handler)(nil)

func (h *handler) CreateUser(c echo.Context) error {
	return h.legacy.CreateUser(c)
}

func (h *handler) ListUsers(c echo.Context) error {
	return h.legacy.ListUsers(c)
}

func (h *handler) GetUserByID(c echo.Context) error {
	return h.legacy.GetUserByID(c)
}

func (h *handler) UpdateUser(c echo.Context) error {
	return h.legacy.UpdateUser(c)
}

func (h *handler) UpdateUserRole(c echo.Context) error {
	return h.legacy.UpdateUserRole(c)
}

func (h *handler) DeleteUser(c echo.Context) error {
	return h.legacy.DeleteUser(c)
}

func (h *handler) ChangePassword(c echo.Context) error {
	return h.legacy.ChangePassword(c)
}

func (h *handler) ToggleUserStatus(c echo.Context) error {
	return h.legacy.ToggleUserStatus(c)
}
