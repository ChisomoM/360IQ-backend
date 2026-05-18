package routes

import (
	"backend/middleware"
	"backend/modules/departments"

	"github.com/labstack/echo/v4"
)

func (r *Router) setupDepartmentRoutes(api *echo.Group, h departments.Handler) {
	departments := api.Group("/departments")
	{
		departments.POST("", h.CreateDepartment, middleware.RequirePermission("departments.create"))
		departments.GET("", h.ListDepartments, middleware.RequirePermission("departments.read"))
		departments.GET("/:id", h.GetDepartment, middleware.RequirePermission("departments.read"))
		departments.PUT("/:id", h.UpdateDepartment, middleware.RequirePermission("departments.update"))
		departments.DELETE("/:id", h.DeleteDepartment, middleware.RequirePermission("departments.delete"))

		// ====================================================================
		// DEPARTMENT DETAILS ENDPOINTS (Phase 5: Route Registration)
		// ====================================================================

		// Department users management
		departments.GET("/:id/users", h.GetDepartmentUsers, middleware.RequirePermission("departments.read"))
		departments.POST("/:id/users", h.AssignUsers, middleware.RequirePermission("departments.manage"))
		departments.DELETE("/:id/users/:userId", h.RemoveUser, middleware.RequirePermission("departments.manage"))
		departments.PUT("/:id/users/:userId/head", h.ToggleHead, middleware.RequirePermission("departments.manage"))
		departments.PUT("/:id/users/:userId/permissions", h.UpdateUserPermissions, middleware.RequirePermission("departments.manage"))

		// Department statistics and documents
		departments.GET("/:id/statistics", h.GetDepartmentStatistics, middleware.RequirePermission("departments.read"))
		departments.GET("/:id/documents", h.GetDepartmentDocuments, middleware.RequirePermission("departments.read"))

		// User search (global or scoped to department)
		departments.GET("/users/search", h.SearchUsers, middleware.RequirePermission("departments.read"))
	}
}
