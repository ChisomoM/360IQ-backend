package routes

import (
	"backend/handlers"
	"backend/middleware"

	"github.com/labstack/echo/v4"
)

func (r *Router) setupAnalyticsRoutes(api *echo.Group, h *handlers.AnalyticsHandler) {
	analytics := api.Group("/analytics")
	{
		// Both endpoints require at least regional view permission
		analytics.GET("/dashboard", h.GetDashboardStats, middleware.RequirePermission("view_region_members"))
		analytics.GET("/regions", h.GetRegionalAnalytics, middleware.RequirePermission("view_region_members"))
		analytics.GET("/export/users", h.ExportUsersCSV, middleware.RequirePermission("view_region_members"))
	}
}
