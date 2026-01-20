package routes

import (
	"backend/handlers"
	"backend/middleware"

	"github.com/labstack/echo/v4"
)

func (r *Router) setupAuditRoutes(api *echo.Group, h *handlers.AuditHandler) {
	audit := api.Group("/audit")
	{
		// Viewing logs requires permission
		audit.GET("", h.ListLogs, middleware.RequirePermission("view_audit_logs"))
		// Creating logs is allowed for any authenticated user
		audit.POST("", h.CreateLog)
	}
}
