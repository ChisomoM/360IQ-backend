package routes

import (
	"backend/middleware"
	"backend/modules/analytics"

	"github.com/labstack/echo/v4"
)

func (r *Router) setupAnalyticsRoutes(api *echo.Group, h analytics.Handler) {
	analyticsGroup := api.Group("/analytics")
	{
		analyticsGroup.GET("/dashboard", h.GetDashboardStats, middleware.RequirePermission("analytics.read"))
		analyticsGroup.GET("/export/csv", h.ExportDocumentsCSV, middleware.RequirePermission("analytics.export"))
		analyticsGroup.GET("/export/pdf", h.ExportAnalyticsPDF, middleware.RequirePermission("analytics.export"))
	}
}
