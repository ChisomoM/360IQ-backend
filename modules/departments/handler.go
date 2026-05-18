package departments

import (
	"backend/handlers"

	"github.com/labstack/echo/v4"
)

type handler struct {
	legacy *handlers.DepartmentHandler
}

var _ Handler = (*handler)(nil)

func (h *handler) CreateDepartment(c echo.Context) error {
	return h.legacy.CreateDepartment(c)
}

func (h *handler) ListDepartments(c echo.Context) error {
	return h.legacy.ListDepartments(c)
}

func (h *handler) GetDepartment(c echo.Context) error {
	return h.legacy.GetDepartment(c)
}

func (h *handler) UpdateDepartment(c echo.Context) error {
	return h.legacy.UpdateDepartment(c)
}

func (h *handler) DeleteDepartment(c echo.Context) error {
	return h.legacy.DeleteDepartment(c)
}

func (h *handler) GetDepartmentUsers(c echo.Context) error {
	return h.legacy.GetDepartmentUsers(c)
}

func (h *handler) GetDepartmentStatistics(c echo.Context) error {
	return h.legacy.GetDepartmentStatistics(c)
}

func (h *handler) GetDepartmentDocuments(c echo.Context) error {
	return h.legacy.GetDepartmentDocuments(c)
}

func (h *handler) AssignUsers(c echo.Context) error {
	return h.legacy.AssignUsers(c)
}

func (h *handler) RemoveUser(c echo.Context) error {
	return h.legacy.RemoveUser(c)
}

func (h *handler) ToggleHead(c echo.Context) error {
	return h.legacy.ToggleHead(c)
}

func (h *handler) UpdateUserPermissions(c echo.Context) error {
	return h.legacy.UpdateUserPermissions(c)
}

func (h *handler) SearchUsers(c echo.Context) error {
	return h.legacy.SearchUsers(c)
}
