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

type PartnershipHandler struct {
	partnershipService *services.PartnershipService
}

func NewPartnershipHandler(partnershipService *services.PartnershipService) *PartnershipHandler {
	return &PartnershipHandler{
		partnershipService: partnershipService,
	}
}

// ListPartnerships returns a list of partnerships
// GET /api/v1/partnerships
func (h *PartnershipHandler) ListPartnerships(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	status := c.QueryParam("status")
	partnerships, err := h.partnershipService.ListPartnerships(tenantDB, status)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to fetch partnerships"))
	}

	return c.JSON(http.StatusOK, response.Success(partnerships))
}

// GetPartnership returns a single partnership
// GET /api/v1/partnerships/:id
func (h *PartnershipHandler) GetPartnership(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid ID format"))
	}
	partnership, err := h.partnershipService.GetPartnershipByID(tenantDB, id)
	if err != nil {
		return c.JSON(http.StatusNotFound, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.Success(partnership))
}

// CreatePartnership creates a new partnership
// POST /api/v1/partnerships
func (h *PartnershipHandler) CreatePartnership(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	var partnership models.Partnership
	if err := c.Bind(&partnership); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	// Set creator from context
	userIDStr, ok := c.Get("user_id").(string)
	if ok {
		partnership.CreatedByID, _ = uuid.Parse(userIDStr)
	}

	if err := h.partnershipService.CreatePartnership(tenantDB, &partnership); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to create partnership"))
	}

	return c.JSON(http.StatusCreated, response.SuccessWithMessage("Partnership created and pending approval", partnership))
}

// UpdatePartnership updates partnership details
// PUT /api/v1/partnerships/:id
func (h *PartnershipHandler) UpdatePartnership(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid ID format"))
	}
	var updates map[string]interface{}
	if err := c.Bind(&updates); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	if err := h.partnershipService.UpdatePartnership(tenantDB, id, updates); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to update partnership"))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Partnership updated successfully", nil))
}

// DeletePartnership removes a partnership
// DELETE /api/v1/partnerships/:id
func (h *PartnershipHandler) DeletePartnership(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid ID format"))
	}
	if err := h.partnershipService.DeletePartnership(tenantDB, id); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to delete partnership"))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Partnership deleted successfully", nil))
}

// ApprovePartnership marks a partnership as active
// POST /api/v1/partnerships/:id/approve
func (h *PartnershipHandler) ApprovePartnership(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid ID format"))
	}
	if err := h.partnershipService.ApprovePartnership(tenantDB, id); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to approve partnership"))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Partnership approved and is now active", nil))
}

// Subscribe subscribes current user to a partnership
// POST /api/v1/partnerships/:id/subscribe
func (h *PartnershipHandler) Subscribe(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	partnershipID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid partnership ID format"))
	}
	userIDStr, ok := c.Get("user_id").(string)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	userID, _ := uuid.Parse(userIDStr)

	if err := h.partnershipService.SubscribeUser(tenantDB, userID, partnershipID); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Subscribed successfully", nil))
}

// Unsubscribe removes user subscription
// POST /api/v1/partnerships/:id/unsubscribe
func (h *PartnershipHandler) Unsubscribe(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	partnershipID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid partnership ID format"))
	}
	userIDStr, ok := c.Get("user_id").(string)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	userID, _ := uuid.Parse(userIDStr)

	if err := h.partnershipService.UnsubscribeUser(tenantDB, userID, partnershipID); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to unsubscribe"))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Unsubscribed successfully", nil))
}

// MySubscriptions returns partnerships subscribed by current user
// GET /api/v1/partnerships/my/subscriptions
func (h *PartnershipHandler) MySubscriptions(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	userIDStr, ok := c.Get("user_id").(string)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	userID, _ := uuid.Parse(userIDStr)

	partnerships, err := h.partnershipService.GetUserSubscriptions(tenantDB, userID)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to fetch subscriptions"))
	}

	return c.JSON(http.StatusOK, response.Success(partnerships))
}
