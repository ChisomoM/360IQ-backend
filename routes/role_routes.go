package routes

import (
	"backend/handlers"
	"backend/middleware"

	"github.com/labstack/echo/v4"
)

func (r *Router) setupRoleRoutes(api *echo.Group, h *handlers.RoleHandler) {
	roles := api.Group("/roles", middleware.GlobalOnly())
	{
		roles.GET("", h.ListRoles)
		roles.GET("/:id", h.GetRole)
		roles.POST("", h.CreateRole)
	}

	permissions := api.Group("/permissions", middleware.GlobalOnly())
	{
		permissions.GET("", h.ListPermissions)
	}
}
