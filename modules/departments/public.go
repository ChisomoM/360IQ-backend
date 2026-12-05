// Package departments is the departments module: departments, their members,
// heads and department-scoped permissions, statistics, documents and user
// search. Every query names the caller's tenant and every create sets it from
// the request, never from the body.
package departments

import (
	"github.com/labstack/echo/v4"
)

// Handler serves /departments. Route middleware checks the departments.* permissions.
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

// NewHandler returns the departments HTTP handler.
func NewHandler() Handler { return &handler{} }
