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
		tenant.GET("/config", h.GetConfig)       // Get complete config (branding + settings)
		tenant.PATCH("/branding", h.UpdateBranding, middleware.RequirePermission("system.settings.update"))
		tenant.POST("/branding/logo", h.UploadLogo, middleware.RequirePermission("system.settings.update"))
	}

	// Meta-level provisioning (protected by system admin permission)
	tenants := api.Group("/tenants")
	{
		tenants.POST("/onboard", h.Onboard, middleware.RequirePermission("system.settings.update"))
	}

	// ControlHub tenant branding routes (protected by system admin permission)
	clients := api.Group("/controlhub/clients")
	{
		clients.POST("/:id/branding/logo", h.UploadLogo, middleware.RequirePermission("system.settings.update"))
	}
}
