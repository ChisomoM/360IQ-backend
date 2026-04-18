package routes

import (
	"backend/handlers"
	"backend/middleware"

	"github.com/labstack/echo/v4"
)

func (r *Router) setupDashboardRoutes(api *echo.Group, h *handlers.DashboardHandler) {
	dashboard := api.Group("/dashboard")
	{
		// Get visible cards for the logged-in user (based on their permissions)
		dashboard.GET("/cards", h.GetCards, middleware.RequirePermission("view_analytics"))

		// Get visible cards grouped by layout zone (top/side/middle)
		dashboard.GET("/cards/grouped", h.GetCardsGroupedByZone, middleware.RequirePermission("view_analytics"))

		// Get escalations data (overdue items)
		dashboard.GET("/escalations", h.GetEscalations, middleware.RequirePermission("view_escalations"))

		// Admin: Get all card definitions
		dashboard.GET("/cards/definitions", h.GetAllCardDefinitions, middleware.RequirePermission("configure_dashboard_cards"))

		// Admin: Create a new card definition
		dashboard.POST("/cards/definitions", h.CreateCardDefinition, middleware.RequirePermission("configure_dashboard_cards"))

		// Admin: Update an existing card definition
		dashboard.PATCH("/cards/definitions/:cardID", h.UpdateCardDefinition, middleware.RequirePermission("configure_dashboard_cards"))
	}
}
