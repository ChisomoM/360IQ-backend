package routes

import (
	"backend/handlers"
	"backend/middleware"

	"github.com/labstack/echo/v4"
)

func (r *Router) setupWorkflowRoutes(api *echo.Group, h *handlers.WorkflowHandler) {
	workflows := api.Group("/workflows")
	{
		workflows.POST("", h.CreateWorkflow, middleware.RequirePermission("manage_documents"))
		workflows.GET("/:id", h.GetWorkflow, middleware.RequirePermission("view_documents"))
		workflows.POST("/steps/:id/approve", h.ApproveStep, middleware.RequirePermission("approve_documents"))
		workflows.POST("/steps/:id/reject", h.RejectStep, middleware.RequirePermission("approve_documents"))
		workflows.GET("/pending", h.GetPendingApprovals, middleware.RequirePermission("approve_documents"))
	}
}
