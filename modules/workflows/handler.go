package workflows

import (
	"backend/handlers"

	"github.com/labstack/echo/v4"
)

// handler delegates all operations to the legacy WorkflowHandler.
type handler struct {
	legacy *handlers.WorkflowHandler
}

// Compile-time interface check
var _ Handler = (*handler)(nil)

func (h *handler) CreateWorkflow(c echo.Context) error       { return h.legacy.CreateWorkflow(c) }
func (h *handler) GetWorkflow(c echo.Context) error          { return h.legacy.GetWorkflow(c) }
func (h *handler) GetDocumentWorkflows(c echo.Context) error { return h.legacy.GetDocumentWorkflows(c) }
func (h *handler) ApproveStep(c echo.Context) error          { return h.legacy.ApproveStep(c) }
func (h *handler) RejectStep(c echo.Context) error           { return h.legacy.RejectStep(c) }
func (h *handler) RequestChanges(c echo.Context) error       { return h.legacy.RequestChanges(c) }
func (h *handler) ListWorkflows(c echo.Context) error        { return h.legacy.ListWorkflows(c) }
func (h *handler) GetPendingApprovals(c echo.Context) error  { return h.legacy.GetPendingApprovals(c) }
