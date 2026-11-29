package routes

import (
	internalMiddleware "backend/middleware"
	"backend/modules/proposals"

	"github.com/labstack/echo/v4"
)

// SetupProposalRoutes registers the review inbox for AI proposals.
//
//	documents.read (proposals.PermInbox) is needed for every endpoint, for now
//	approve, deny and edit also need the permission of the proposal type's hook,
//	checked by proposals.Service; list and get show only those types
func (r *Router) SetupProposalRoutes(api *echo.Group, h *proposals.Handler) {
	inbox := internalMiddleware.RequirePermission(proposals.PermInbox)

	g := api.Group("/proposals")
	g.GET("", h.List, inbox)
	g.GET("/:id", h.Get, inbox)
	g.PUT("/:id", h.SaveEdit, inbox)
	g.POST("/:id/approve", h.Approve, inbox)
	g.POST("/:id/deny", h.Deny, inbox)
}
