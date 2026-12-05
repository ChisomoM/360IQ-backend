package routes

import (
	internalMiddleware "backend/middleware"
	"backend/modules/deals"
	"backend/modules/profiles"

	"github.com/labstack/echo/v4"
)

// setupDealRoutes registers deals (see docs/DEALS_API.md).
//
//	deals.view       lists and opens deals in the caller's scope
//	deals.manage     creates, edits and moves deals, the committee and notes
//	deals.configure  stages, gates, loss reasons and exchange rates
//	profiles.view    is also needed, because deals show companies and people
//
// Scope (own, department or all), value masking (deals.view_value) and gate
// overrides (deals.override_gate) are decided in the handlers and the service.
func (r *Router) setupDealRoutes(api *echo.Group, h *deals.Handler) {
	if h == nil {
		return
	}
	view := internalMiddleware.RequirePermission(deals.PermView)
	manage := internalMiddleware.RequirePermission(deals.PermManage)
	configure := internalMiddleware.RequirePermission(deals.PermConfig)
	viewProfiles := internalMiddleware.RequirePermission(profiles.PermView)

	g := api.Group("/deals")
	g.GET("/meta", h.Meta, view)
	g.GET("/settings", h.Settings, view)
	g.GET("/summary", h.Summary, view, viewProfiles)
	g.GET("", h.List, view, viewProfiles)
	g.POST("", h.Create, manage, viewProfiles)

	g.POST("/stages", h.AddStage, configure)
	g.PUT("/stages/order", h.ReorderStages, configure)
	g.PUT("/stages/:stageId", h.UpdateStage, configure)
	g.DELETE("/stages/:stageId", h.RemoveStage, configure)
	g.POST("/loss-reasons", h.AddLossReason, configure)
	g.PUT("/loss-reasons/:reasonId", h.UpdateLossReason, configure)
	g.POST("/rates", h.SetRate, configure)
	g.DELETE("/rates/:rateId", h.RemoveRate, configure)

	g.GET("/:id", h.Get, view, viewProfiles)
	g.PATCH("/:id", h.Update, manage, viewProfiles)
	g.DELETE("/:id", h.Delete, manage, viewProfiles)
	g.POST("/:id/move", h.Move, manage, viewProfiles)
	g.POST("/:id/contacts", h.AddContact, manage, viewProfiles)
	g.PATCH("/:id/contacts/:contactId", h.UpdateContact, manage, viewProfiles)
	g.DELETE("/:id/contacts/:contactId", h.RemoveContact, manage, viewProfiles)
	g.GET("/:id/timeline", h.Timeline, view, viewProfiles)
	g.POST("/:id/notes", h.AddNote, manage, viewProfiles)
}
