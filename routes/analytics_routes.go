package routes

import (
	"backend/handlers"
	"backend/middleware"

	"github.com/labstack/echo/v4"
)

func (r *Router) setupAnalyticsRoutes(api *echo.Group, h *handlers.AnalyticsHandler) {
	analytics := api.Group("/analytics")
	{
		analytics.GET("/dashboard", h.GetDashboardStats, middleware.RequirePermission("view_program_analytics"))
		analytics.GET("/export/csv", h.ExportDocumentsCSV, middleware.RequirePermission("export_analytics_data"))
		analytics.GET("/export/pdf", h.ExportAnalyticsPDF, middleware.RequirePermission("export_analytics_data"))
	}
}
