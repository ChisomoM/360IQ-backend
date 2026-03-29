package routes

import (
	"backend/handlers"
	"backend/middleware"

	"github.com/labstack/echo/v4"
)

// setupControlHubRoutes registers ControlHub routes
// These routes are separate from tenant routes and manage client/tenant provisioning
func (r *Router) setupControlHubRoutes(e *echo.Echo, h *handlers.TenantHandler) {
	// ControlHub Auth — public endpoint, no middleware required
	auth := e.Group("/api/v1/controlhub/auth")
	{
		auth.POST("/login", h.LoginAvecAdmin)
	}

	// Protected ControlHub routes — require JWT + ControlHubOnly middleware
	controlhub := e.Group("/api/v1/controlhub")
	controlhub.Use(middleware.JWTMiddleware(r.Config))
	controlhub.Use(middleware.ControlHubOnly())
	{
		// Client management
		clients := controlhub.Group("/clients")
		{
			clients.GET("", h.ListClients)
			clients.GET("/:id", h.GetClient)
			clients.POST("/onboard", h.Onboard)
		}

		// Client branding (scoped to /controlhub)
		branding := controlhub.Group("/clients/:id/branding")
		{
			branding.GET("", h.GetBranding)
			branding.PATCH("", h.UpdateBranding)
		}

		// Client settings
		settings := controlhub.Group("/clients/:id/settings")
		{
			settings.GET("", h.GetSettings)
			settings.PATCH("", h.UpdateSettings)
		}
	}
}
