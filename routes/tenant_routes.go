package routes

import (
	"backend/handlers"
	"backend/middleware"

	"github.com/labstack/echo/v4"
)

func (r *Router) setupTenantRoutes(api *echo.Group, h *handlers.TenantHandler) {
	// Tenant-specific settings (Requires normal login + settings permission)
	tenant := api.Group("/tenant")
	{
		tenant.GET("/branding", h.GetBranding) // Publicly available within tenant?
		tenant.PATCH("/branding", h.UpdateBranding, middleware.RequirePermission("system_settings"))
	}

	// Meta-level provisioning (In a real app, this would be on a separate 'admin' domain
	// or protected by a SuperAdmin check. For this migration, we'll use a specific permission)
	tenants := api.Group("/tenants")
	{
		tenants.POST("/onboard", h.Onboard, middleware.GlobalOnly())
	}
}
