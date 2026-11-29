package routes

import (
	internalMiddleware "backend/middleware"
	"backend/modules/profiles"
	"backend/modules/research"

	"github.com/labstack/echo/v4"
)

// SetupResearchRoutes registers ResearchIQ.
//
//	GET  /research/companies/:id       profiles.view    overview of the research tab
//	POST /research/companies/:id/runs  profiles.manage  start research
//	GET  /research/runs/:id            profiles.view    one run and its log
//	POST /research/runs/:id/cancel     profiles.view    only the starter or an admin succeeds
//
// Suggestions are reviewed through the proposals routes.
func (r *Router) SetupResearchRoutes(api *echo.Group, h *research.Handler) {
	view := internalMiddleware.RequirePermission(profiles.PermView)
	manage := internalMiddleware.RequirePermission(profiles.PermManage)

	g := api.Group("/research")
	g.GET("/companies/:id", h.Overview, view)
	g.POST("/companies/:id/runs", h.Start, manage)
	g.GET("/runs/:id", h.GetRun, view)
	g.POST("/runs/:id/cancel", h.Cancel, view)
}
