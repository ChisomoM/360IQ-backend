package routes

import (
	"backend/handlers"
	"backend/middleware"

	"github.com/labstack/echo/v4"
)

func (r *Router) setupRoleRoutes(api *echo.Group, h *handlers.RoleHandler) {
	roles := api.Group("/roles")
	{
		roles.GET("", h.ListRoles, middleware.RequirePermission("roles.read"))
		roles.GET("/:id", h.GetRole, middleware.RequirePermission("roles.read"))
		roles.POST("", h.CreateRole, middleware.RequirePermission("roles.manage"))
	}

	permissions := api.Group("/permissions")
	{
		permissions.GET("", h.ListPermissions, middleware.RequirePermission("permissions.read"))
	}
}
