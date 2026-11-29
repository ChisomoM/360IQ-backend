package routes

import (
	internalMiddleware "backend/middleware"
	"backend/modules/contracts"
	"backend/modules/profiles"

	"github.com/labstack/echo/v4"
)

// setupContractRoutes registers ContractIQ.
//
//	contracts.view    lists and opens contracts, and the caller's renewal alerts
//	contracts.manage  adds contracts and reviews their terms
//	profiles.view     is also needed where a company is shown or chosen
//
// Each contract is also checked against its document's access rules in the
// handlers: a contract is a document with the same access.
func (r *Router) setupContractRoutes(api *echo.Group, h *contracts.Handler) {
	if h == nil {
		return
	}
	view := internalMiddleware.RequirePermission(contracts.PermView)
	manage := internalMiddleware.RequirePermission(contracts.PermManage)
	viewProfiles := internalMiddleware.RequirePermission(profiles.PermView)

	g := api.Group("/contracts")
	g.GET("/meta", h.Meta, view)
	g.GET("/alerts", h.Alerts, view, viewProfiles)
	g.POST("/alerts/:alertId/read", h.ReadAlert, view, viewProfiles)
	g.GET("", h.List, view, viewProfiles)
	g.POST("", h.Create, manage, viewProfiles)
	g.GET("/:id", h.Get, view, viewProfiles)
	g.PUT("/:id", h.Update, manage, viewProfiles)
	g.POST("/:id/reread", h.Reread, manage, viewProfiles)
	g.POST("/:id/terms", h.AddTerm, manage, viewProfiles)
	g.POST("/:id/terms/:termId/confirm", h.ConfirmTerm, manage, viewProfiles)
	g.PUT("/:id/terms/:termId", h.EditTerm, manage, viewProfiles)
	g.POST("/:id/terms/:termId/reject", h.RejectTerm, manage, viewProfiles)
}
