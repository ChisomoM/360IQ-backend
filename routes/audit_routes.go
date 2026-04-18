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
		audit.GET("", h.ListLogs, middleware.RequirePermission("audit.read"))
		// Writing logs requires permission to prevent audit log poisoning
		audit.POST("", h.CreateLog, middleware.RequirePermission("audit.write"))
	}
}
