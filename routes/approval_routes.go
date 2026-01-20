package routes

import (
	"backend/handlers"

	"github.com/labstack/echo/v4"
)

func (r *Router) setupApprovalRoutes(api *echo.Group, approvalHandler *handlers.ApprovalHandler) {
	approvals := api.Group("/approvals")
	{
		approvals.GET("", approvalHandler.ListRequests)
		approvals.GET("/:id", approvalHandler.GetRequest)
		approvals.POST("", approvalHandler.CreateRequest)
		approvals.POST("/:id/respond", approvalHandler.RespondToRequest)
	}
}
