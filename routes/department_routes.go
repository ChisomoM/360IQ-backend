package routes

import (
	"backend/handlers"
	"backend/middleware"

	"github.com/labstack/echo/v4"
)

func (r *Router) setupDepartmentRoutes(api *echo.Group, h *handlers.DepartmentHandler) {
	departments := api.Group("/departments")
	{
		departments.POST("", h.CreateDepartment, middleware.RequirePermission("manage_departments"))
		departments.GET("", h.ListDepartments, middleware.RequirePermission("view_departments"))
		departments.GET("/:id", h.GetDepartment, middleware.RequirePermission("view_departments"))
		departments.PUT("/:id", h.UpdateDepartment, middleware.RequirePermission("manage_departments"))
		departments.DELETE("/:id", h.DeleteDepartment, middleware.RequirePermission("manage_departments"))
	}
}
