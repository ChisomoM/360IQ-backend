package routes

import (
	"backend/handlers"
	"backend/middleware"

	"github.com/labstack/echo/v4"
)

func (r *Router) setupAnalyticsRoutes(api *echo.Group, h *handlers.AnalyticsHandler) {
	analytics := api.Group("/analytics")
	{
		// Legacy endpoints (Union/Member focused)
		analytics.GET("/dashboard", h.GetDashboardStats, middleware.RequirePermission("view_region_members"))
		analytics.GET("/regions", h.GetRegionalAnalytics, middleware.RequirePermission("view_region_members"))
		analytics.GET("/export/users", h.ExportUsersCSV, middleware.RequirePermission("view_region_members"))

		// Student Analytics Endpoints
		analytics.GET("/students/status-distribution", h.GetStudentStatusDistribution, middleware.RequirePermission("view_enrollment_analytics"))
		analytics.GET("/students/enrollment-trends", h.GetEnrollmentTrends, middleware.RequirePermission("view_enrollment_analytics"))

		// Application Analytics Endpoints
		analytics.GET("/applications/volume-metrics", h.GetApplicationVolumeMetrics, middleware.RequirePermission("view_application_analytics"))
		analytics.GET("/applications/approval-rates", h.GetApprovalRates, middleware.RequirePermission("view_application_analytics"))
		analytics.GET("/applications/funnel", h.GetApplicationFunnel, middleware.RequirePermission("view_application_analytics"))

		// Program Analytics Endpoints
		analytics.GET("/programs/popularity-ranking", h.GetProgramPopularity, middleware.RequirePermission("view_program_analytics"))
	}
}
