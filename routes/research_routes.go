package routes

import (
	internalMiddleware "backend/middleware"
	"backend/modules/profiles"
	"backend/modules/research"

	"github.com/labstack/echo/v4"
)

// SetupResearchRoutes registers ResearchIQ.
//
//	GET  /research/companies/:id       profiles.view    research tab: newest report, history, spend
//	POST /research/companies/:id/runs  profiles.manage  start a report
//	GET  /research/reports/:id         profiles.view    one report
//	POST /research/reports/:id/cancel  profiles.view    only the starter or an admin succeeds
//	GET  /research/runs/:id            profiles.view    one section run and its log
//	GET  /research/settings            profiles.view    "About your business"
//	PUT  /research/settings            system.settings  change it
//
// Suggestions are reviewed through the proposals routes.
func (r *Router) SetupResearchRoutes(api *echo.Group, h *research.Handler) {
	view := internalMiddleware.RequirePermission(profiles.PermView)
	manage := internalMiddleware.RequirePermission(profiles.PermManage)
	settings := internalMiddleware.RequirePermission(research.PermSettings)

	g := api.Group("/research")
	g.GET("/companies/:id", h.Overview, view)
	g.POST("/companies/:id/runs", h.Start, manage)
	g.GET("/reports/:id", h.GetReport, view)
	g.POST("/reports/:id/cancel", h.CancelReport, view)
	g.GET("/runs/:id", h.GetRun, view)
	g.GET("/settings", h.GetSettings, view)
	g.PUT("/settings", h.SaveSettings, settings)
}
