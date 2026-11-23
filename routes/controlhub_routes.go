package routes

import (
	"backend/middleware"
	"backend/modules/tenants"

	"github.com/labstack/echo/v4"
)

// setupControlHubRoutes registers ControlHub routes
// These routes are separate from tenant routes and manage client/tenant provisioning
func (r *Router) setupControlHubRoutes(e *echo.Echo, tenantHandler tenants.Handler) {
	// ControlHub Auth — completely separate authentication system
	// Uses /controlhub/auth path (without /api/v1) to distinguish from tenant auth
	auth := e.Group("/controlhub/auth")
	{
		auth.POST("/login", tenantHandler.LoginIQ360Admin)
		auth.POST("/refresh", tenantHandler.RefreshToken)
		auth.POST("/logout", tenantHandler.Logout)
	}

	// DEPRECATION WARNING: /api/v1/controlhub paths are deprecated as of v1.1
	// Use /controlhub paths instead (without /api/v1 prefix)
	// Will be removed in v2.0 - keep for backward compatibility during transition
	authV1 := e.Group("/api/v1/controlhub/auth")
	{
		authV1.POST("/login", tenantHandler.LoginIQ360Admin)
		authV1.POST("/refresh", tenantHandler.RefreshToken)
		authV1.POST("/logout", tenantHandler.Logout)
	}

	// Protected ControlHub routes — require JWT + ControlHubOnly middleware
	controlhub := e.Group("/api/v1/controlhub")
	controlhub.Use(middleware.JWTMiddleware(r.Config))
	controlhub.Use(middleware.ControlHubOnly())
	{
		// Client management
		clients := controlhub.Group("/clients")
		{
			clients.GET("", tenantHandler.ListClients)
			clients.GET("/:id", tenantHandler.GetClient)
			clients.GET("/:id/admins", tenantHandler.GetClientAdmins)
			clients.POST("/:id/admins", tenantHandler.CreateClientAdmin)
			clients.POST("/onboard", tenantHandler.Onboard)
		}

		// Client branding (scoped to /controlhub)
		branding := controlhub.Group("/clients/:id/branding")
		{
			branding.GET("", tenantHandler.GetBranding)
			branding.PATCH("", tenantHandler.UpdateBranding)
			branding.POST("/logo", tenantHandler.UploadLogo)
		}

		// Client settings
		settings := controlhub.Group("/clients/:id/settings")
		{
			settings.GET("", tenantHandler.GetSettings)
			settings.PATCH("", tenantHandler.UpdateSettings)
		}
	}
}
