package routes

import (
	"backend/handlers"
	"backend/middleware"

	"github.com/labstack/echo/v4"
)

func (r *Router) setupAnalyticsRoutes(api *echo.Group, h *handlers.AnalyticsHandler) {
	analytics := api.Group("/analytics")
	{
		analytics.GET("/dashboard", h.GetDashboardStats, middleware.RequirePermission("analytics.read"))
		analytics.GET("/export/csv", h.ExportDocumentsCSV, middleware.RequirePermission("analytics.export"))
		analytics.GET("/export/pdf", h.ExportAnalyticsPDF, middleware.RequirePermission("analytics.export"))
	}
}
