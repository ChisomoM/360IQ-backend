package workflows

import (
	"backend/handlers"

	"github.com/labstack/echo/v4"
)

// Handler defines HTTP handlers for the workflows domain.
// Each method maps directly to a route in setupWorkflowRoutes.
type Handler interface {
	CreateWorkflow(c echo.Context) error
	GetWorkflow(c echo.Context) error
	GetDocumentWorkflows(c echo.Context) error
	ApproveStep(c echo.Context) error
	RejectStep(c echo.Context) error
	RequestChanges(c echo.Context) error
	ListWorkflows(c echo.Context) error
	GetPendingApprovals(c echo.Context) error
}

// NewHandler wraps the legacy WorkflowHandler to satisfy the Handler interface.
// During Phase 4 this is a delegation shim; logic migrates fully in Phase 6.
func NewHandler(legacy *handlers.WorkflowHandler) Handler {
	return &handler{legacy: legacy}
}
