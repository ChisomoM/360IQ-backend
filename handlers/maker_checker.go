package handlers

import (
	"backend/models"
	"backend/pkg/response"
	"backend/services"
	"net/http"

	// "strconv"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

type MakerCheckerHandler struct {
	mcService *services.MakerCheckerService
}

func NewMakerCheckerHandler(mcService *services.MakerCheckerService) *MakerCheckerHandler {
	return &MakerCheckerHandler{
		mcService: mcService,
	}
}

// GetActionCodes returns all available action codes grouped by resource
// GET /api/v1/admin/maker-checker/action-codes
func (h *MakerCheckerHandler) GetActionCodes(c echo.Context) error {
	codes := response.GetAllActionCodes()
	return c.JSON(http.StatusOK, response.Success(codes))
}

// CreateRule creates new MC rule
// POST /api/v1/admin/maker-checker/rules
// Request body: { "name": "...", "action_code": "user.create", "required_approvals": 2, "approver_slug": "admin" }
func (h *MakerCheckerHandler) CreateRule(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	tenantID := c.Get("tenantID").(string)

	var rule models.MakerCheckerRule
	if err := c.Bind(&rule); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request payload"))
	}

	rule.TenantID = tenantID

	if err := h.mcService.CreateRule(tenantDB, &rule); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	return c.JSON(http.StatusCreated, response.SuccessWithMessage("Maker-checker rule created successfully", rule))
}

// GetRules lists all MC rules with optional filters
// GET /api/v1/admin/maker-checker/rules?is_active=true&action_code=user.create
func (h *MakerCheckerHandler) GetRules(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)

	filters := make(map[string]interface{})
	if isActiveStr := c.QueryParam("is_active"); isActiveStr != "" {
		filters["is_active"] = isActiveStr == "true"
	}
	if actionCode := c.QueryParam("action_code"); actionCode != "" {
		filters["action_code"] = actionCode
	}

	rules, err := h.mcService.GetRules(tenantDB, filters)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to fetch rules"))
	}

	return c.JSON(http.StatusOK, response.Success(rules))
}

// GetRuleByID fetches single rule
// GET /api/v1/admin/maker-checker/rules/:ruleId
func (h *MakerCheckerHandler) GetRuleByID(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)
	ruleIDStr := c.Param("ruleId")

	ruleID, err := uuid.Parse(ruleIDStr)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid rule ID"))
	}

	rule, err := h.mcService.GetRuleByID(tenantDB, ruleID)
	if err != nil {
		return c.JSON(http.StatusNotFound, response.Error("Rule not found"))
	}

	return c.JSON(http.StatusOK, response.Success(rule))
}

// UpdateRule updates MC rule
// PUT /api/v1/admin/maker-checker/rules/:ruleId
// Request body: { "required_approvals": 3, "is_active": false }
func (h *MakerCheckerHandler) UpdateRule(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)
	ruleIDStr := c.Param("ruleId")

	ruleID, err := uuid.Parse(ruleIDStr)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid rule ID"))
	}

	var updates map[string]interface{}
	if err := c.Bind(&updates); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request payload"))
	}

	if err := h.mcService.UpdateRule(tenantDB, ruleID, updates); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Rule updated successfully", nil))
}

// ToggleRule toggles rule active status
// POST /api/v1/admin/maker-checker/rules/:ruleId/toggle
func (h *MakerCheckerHandler) ToggleRule(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)
	ruleIDStr := c.Param("ruleId")

	ruleID, err := uuid.Parse(ruleIDStr)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid rule ID"))
	}

	if err := h.mcService.ToggleRule(tenantDB, ruleID); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to toggle rule"))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Rule toggled successfully", nil))
}

// DeleteRule soft deletes rule
// DELETE /api/v1/admin/maker-checker/rules/:ruleId
func (h *MakerCheckerHandler) DeleteRule(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)
	ruleIDStr := c.Param("ruleId")

	ruleID, err := uuid.Parse(ruleIDStr)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid rule ID"))
	}

	if err := h.mcService.DeleteRule(tenantDB, ruleID); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to delete rule"))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Rule deleted successfully", nil))
}

// CreateRequest initiates MC request
// POST /api/v1/maker-checker/requests
// Request body: { "action_code": "user.create", "resource_type": "user", "resource_id": "uuid", "request_data": {...} }
func (h *MakerCheckerHandler) CreateRequest(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)
	tenantID := c.Get("tenantID").(string)

	var req models.MakerCheckerRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request payload"))
	}

	// Set initiator from JWT context
	userIDStr := c.Get("user_id").(string)
	userID, _ := uuid.Parse(userIDStr)
	req.InitiatorUserID = userID
	req.TenantID = tenantID

	if err := h.mcService.CreateRequest(tenantDB, &req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	return c.JSON(http.StatusCreated, response.SuccessWithMessage("Maker-checker request created successfully", req))
}

// GetRequests lists MC requests with filters
// GET /api/v1/maker-checker/requests?status=pending&action_code=user.create
func (h *MakerCheckerHandler) GetRequests(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)

	filters := make(map[string]interface{})
	if status := c.QueryParam("status"); status != "" {
		filters["status"] = status
	}
	if actionCode := c.QueryParam("action_code"); actionCode != "" {
		filters["action_code"] = actionCode
	}

	requests, err := h.mcService.GetRequests(tenantDB, filters)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to fetch requests"))
	}

	return c.JSON(http.StatusOK, response.Success(requests))
}

// GetRequestByID fetches single request
// GET /api/v1/maker-checker/requests/:requestId
func (h *MakerCheckerHandler) GetRequestByID(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)
	requestIDStr := c.Param("requestId")

	requestID, err := uuid.Parse(requestIDStr)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request ID"))
	}

	request, err := h.mcService.GetRequestByID(tenantDB, requestID)
	if err != nil {
		return c.JSON(http.StatusNotFound, response.Error("Request not found"))
	}

	return c.JSON(http.StatusOK, response.Success(request))
}

// ApproveRequest approves MC request
// POST /api/v1/maker-checker/requests/:requestId/approve
// Request body: { "comment": "..." }
func (h *MakerCheckerHandler) ApproveRequest(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)
	requestIDStr := c.Param("requestId")

	requestID, err := uuid.Parse(requestIDStr)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request ID"))
	}

	var req struct {
		Comment string `json:"comment"`
	}
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request payload"))
	}

	// Get approver from JWT context
	userIDStr := c.Get("user_id").(string)
	userID, _ := uuid.Parse(userIDStr)

	if err := h.mcService.ApproveRequest(tenantDB, requestID, userID, req.Comment); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Request approved successfully", nil))
}

// RejectRequest rejects MC request
// POST /api/v1/maker-checker/requests/:requestId/reject
// Request body: { "reason": "..." }
func (h *MakerCheckerHandler) RejectRequest(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)
	requestIDStr := c.Param("requestId")

	requestID, err := uuid.Parse(requestIDStr)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request ID"))
	}

	var req struct {
		Comment string `json:"comment"`
	}
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request payload"))
	}

	// Get approver from JWT context
	userIDStr := c.Get("user_id").(string)
	userID, _ := uuid.Parse(userIDStr)

	if err := h.mcService.RejectRequest(tenantDB, requestID, userID, req.Comment); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Request rejected successfully", nil))
}

// ExecuteRequest executes an approved maker-checker request
// POST /api/v1/maker-checker/requests/:requestId/execute
func (h *MakerCheckerHandler) ExecuteRequest(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	requestIDStr := c.Param("requestId")
	requestID, err := uuid.Parse(requestIDStr)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request ID"))
	}

	// Get request to verify status
	req, err := h.mcService.GetRequestByID(tenantDB, requestID)
	if err != nil {
		return c.JSON(http.StatusNotFound, response.Error("Request not found"))
	}

	// Verify request is approved
	if req.Status != models.MCRequestApproved {
		return c.JSON(http.StatusBadRequest, response.Error("Request must be approved before execution"))
	}

	// Execute the request (sets status to executed and executed_at timestamp)
	if err := h.mcService.ExecuteRequest(tenantDB, requestID); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Request executed successfully", nil))
}
