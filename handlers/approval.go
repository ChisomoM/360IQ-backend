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

type ApprovalHandler struct {
	approvalService *services.ApprovalService
}

func NewApprovalHandler(approvalService *services.ApprovalService) *ApprovalHandler {
	return &ApprovalHandler{
		approvalService: approvalService,
	}
}

// ListRequests returns a list of approval requests
// GET /api/v1/approvals
func (h *ApprovalHandler) ListRequests(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	status := c.QueryParam("status")
	role := c.QueryParam("role")

	requests, err := h.approvalService.ListRequests(tenantDB, status, role)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to fetch approval requests"))
	}

	return c.JSON(http.StatusOK, response.Success(requests))
}

// GetRequest returns a single approval request
// GET /api/v1/approvals/:id
func (h *ApprovalHandler) GetRequest(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid ID format"))
	}
	req, err := h.approvalService.GetRequestByID(tenantDB, id)
	if err != nil {
		return c.JSON(http.StatusNotFound, response.Error("Approval request not found"))
	}

	return c.JSON(http.StatusOK, response.Success(req))
}

// CreateRequest creates a new approval request
// POST /api/v1/approvals
func (h *ApprovalHandler) CreateRequest(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	var req models.ApprovalRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	// Set requester from context
	userIDStr, ok := c.Get("user_id").(string)
	if ok {
		req.RequesterID, _ = uuid.Parse(userIDStr)
	}

	if err := h.approvalService.CreateRequest(tenantDB, &req); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusCreated, response.SuccessWithMessage("Approval request created", req))
}

// RespondToRequest approves or rejects a request
// POST /api/v1/approvals/:id/respond
func (h *ApprovalHandler) RespondToRequest(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid ID format"))
	}

	var body struct {
		Status   string `json:"status"` // approved, rejected, more_info
		Comments string `json:"comments"`
	}
	if err := c.Bind(&body); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	// Get actor ID from context
	userIDStr, ok := c.Get("user_id").(string)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	actorID, _ := uuid.Parse(userIDStr)

	if err := h.approvalService.UpdateStatus(tenantDB, id, actorID, body.Status, body.Comments); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to update status: "+err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Response recorded successfully", nil))
}
