package handlers

import (
	"backend/models"
	"backend/pkg/response"
	"backend/services"
	"net/http"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

type WorkflowHandler struct {
	workflowService *services.WorkflowService
}

func NewWorkflowHandler(wfService *services.WorkflowService) *WorkflowHandler {
	return &WorkflowHandler{
		workflowService: wfService,
	}
}

// CreateWorkflow handles POST /api/v1/workflows
func (h *WorkflowHandler) CreateWorkflow(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	actorIDStr, _ := c.Get("user_id").(string)
	actorID, _ := uuid.Parse(actorIDStr)

	var req struct {
		DocumentID   uuid.UUID             `json:"document_id"`
		WorkflowType string                `json:"workflow_type"`
		Steps        []models.WorkflowStep `json:"steps"`
	}
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	if err := h.workflowService.CreateWorkflow(tenantDB, req.DocumentID, actorID, req.WorkflowType, req.Steps); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusCreated, response.SuccessWithMessage("Workflow initiated successfully", nil))
}

// GetWorkflow handles GET /api/v1/workflows/:id
func (h *WorkflowHandler) GetWorkflow(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid workflow ID"))
	}

	wf, err := h.workflowService.GetWorkflow(tenantDB, id)
	if err != nil {
		return c.JSON(http.StatusNotFound, response.Error("Workflow not found"))
	}

	return c.JSON(http.StatusOK, response.Success(wf))
}

// ApproveStep handles POST /api/v1/workflows/steps/:id/approve
func (h *WorkflowHandler) ApproveStep(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid step ID"))
	}

	actorIDStr, _ := c.Get("user_id").(string)
	actorID, _ := uuid.Parse(actorIDStr)

	var req struct {
		Comments string `json:"comments"`
	}
	c.Bind(&req)

	if err := h.workflowService.ApproveStep(tenantDB, id, actorID, req.Comments); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Step approved successfully", nil))
}

// RejectStep handles POST /api/v1/workflows/steps/:id/reject
func (h *WorkflowHandler) RejectStep(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid step ID"))
	}

	actorIDStr, _ := c.Get("user_id").(string)
	actorID, _ := uuid.Parse(actorIDStr)

	var req struct {
		Comments string `json:"comments"`
	}
	c.Bind(&req)

	if err := h.workflowService.RejectStep(tenantDB, id, actorID, req.Comments); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Step rejected and workflow cancelled", nil))
}

// RequestChanges handles POST /api/v1/workflows/steps/:id/request-changes
func (h *WorkflowHandler) RequestChanges(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid step ID"))
	}

	actorIDStr, _ := c.Get("user_id").(string)
	actorID, _ := uuid.Parse(actorIDStr)

	var req struct {
		Comments string `json:"comments"`
	}
	c.Bind(&req)

	if err := h.workflowService.RequestChanges(tenantDB, id, actorID, req.Comments); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Changes requested and document returned for revision", nil))
}

// GetDocumentWorkflows handles GET /api/v1/documents/:id/workflows
func (h *WorkflowHandler) GetDocumentWorkflows(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	docID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid document ID"))
	}

	workflows, err := h.workflowService.GetDocumentWorkflows(tenantDB, docID)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to fetch workflows"))
	}

	return c.JSON(http.StatusOK, response.Success(workflows))
}

// ListWorkflows handles GET /api/v1/workflows
func (h *WorkflowHandler) ListWorkflows(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	workflows, err := h.workflowService.ListWorkflows(tenantDB)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to fetch workflows"))
	}

	return c.JSON(http.StatusOK, response.Success(workflows))
}

// GetPendingApprovals handles GET /api/v1/workflows/pending
func (h *WorkflowHandler) GetPendingApprovals(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	// Get actor for scoping
	var actor models.User
	userIDStr, ok := c.Get("user_id").(string)
	if !ok || userIDStr == "" {
		return c.JSON(http.StatusUnauthorized, response.Error("User ID not found in token"))
	}

	if err := tenantDB.First(&actor, "id = ?", userIDStr).Error; err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}

	steps, err := h.workflowService.GetPendingApprovals(tenantDB, &actor)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to fetch pending approvals"))
	}

	return c.JSON(http.StatusOK, response.Success(steps))
}
