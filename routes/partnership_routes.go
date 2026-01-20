package routes

import (
	"backend/handlers"
	"backend/middleware"

	"github.com/labstack/echo/v4"
)

func (r *Router) setupPartnershipRoutes(api *echo.Group, partnershipHandler *handlers.PartnershipHandler) {
	partnerships := api.Group("/partnerships")
	{
		partnerships.GET("", partnershipHandler.ListPartnerships, middleware.RequirePermission("view_partnerships"))
		partnerships.GET("/:id", partnershipHandler.GetPartnership, middleware.RequirePermission("view_partnerships"))

		// Management
		mgmt := partnerships.Group("", middleware.GlobalOnly())
		{
			mgmt.POST("", partnershipHandler.CreatePartnership, middleware.RequirePermission("manage_partnerships"))
			mgmt.PUT("/:id", partnershipHandler.UpdatePartnership, middleware.RequirePermission("manage_partnerships"))
			mgmt.DELETE("/:id", partnershipHandler.DeletePartnership, middleware.RequirePermission("manage_partnerships"))
			mgmt.POST("/:id/approve", partnershipHandler.ApprovePartnership, middleware.RequirePermission("manage_partnerships"))
		}

		partnerships.POST("/:id/subscribe", partnershipHandler.Subscribe, middleware.RequirePermission("view_partnerships"))
		partnerships.POST("/:id/unsubscribe", partnershipHandler.Unsubscribe, middleware.RequirePermission("view_partnerships"))
		partnerships.GET("/my/subscriptions", partnershipHandler.MySubscriptions, middleware.RequirePermission("view_partnerships"))
	}
}
