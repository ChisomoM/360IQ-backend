package routes

import (
	internalMiddleware "backend/middleware"
	"backend/modules/agents"

	"github.com/labstack/echo/v4"
)

// SetupReportRoutes registers the read-only AI cost views. Every endpoint needs
// agents.PermAICosts (system.settings, held by the administrator roles) and
// shows the caller's tenant only.
func (r *Router) SetupReportRoutes(api *echo.Group, h *agents.ReportHandler) {
	admin := internalMiddleware.RequirePermission(agents.PermAICosts)

	g := api.Group("/ai-costs")
	g.GET("/tenant", h.Tenant, admin)
	g.GET("/features", h.Features, admin)
	g.GET("/companies", h.Companies, admin)
	g.GET("/runs", h.Runs, admin)
	g.GET("/runs/:id", h.Run, admin)
}
