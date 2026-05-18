package routes

import (
	"backend/middleware"
	"backend/modules/workflows"

	"github.com/labstack/echo/v4"
)

func (r *Router) setupWorkflowRoutes(api *echo.Group, h workflows.Handler) {
	workflows := api.Group("/workflows")
	{
		workflows.GET("", h.ListWorkflows, middleware.RequirePermission("workflows.read"))
		workflows.POST("", h.CreateWorkflow, middleware.RequirePermission("workflows.create"))
		workflows.GET("/:id", h.GetWorkflow, middleware.RequirePermission("workflows.read"))
		workflows.POST("/steps/:id/approve", h.ApproveStep, middleware.RequirePermission("workflows.approve"))
		workflows.POST("/steps/:id/reject", h.RejectStep, middleware.RequirePermission("workflows.approve"))
		workflows.POST("/steps/:id/request-changes", h.RequestChanges, middleware.RequirePermission("workflows.approve"))
		workflows.GET("/pending", h.GetPendingApprovals, middleware.RequirePermission("workflows.approve"))
	}

	// Document-scoped workflow listing: GET /documents/:id/workflows
	api.GET("/documents/:id/workflows", h.GetDocumentWorkflows, middleware.RequirePermission("documents.read"))
}
