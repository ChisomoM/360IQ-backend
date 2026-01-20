package routes

import (
	"backend/handlers"
	"backend/middleware"

	"github.com/labstack/echo/v4"
)

func (r *Router) setupApplicationRoutes(v1 *echo.Group, appGroup *echo.Group, h *handlers.ApplicationHandler) {
	// Public application submission
	v1.POST("/applications", h.CreateApplication)

	// Protected application management
	{
		appGroup.GET("", h.ListApplications, middleware.RequirePermission("view_applications"))
		appGroup.GET("/:id", h.GetApplication, middleware.RequirePermission("view_applications"))
		appGroup.POST("/:id/approve", h.ApproveApplication, middleware.RequirePermission("manage_applications"))
		appGroup.POST("/:id/reject", h.RejectApplication, middleware.RequirePermission("manage_applications"))
	}
}
