package handlers

import (
	"backend/pkg/response"
	"backend/services"
	"net/http"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

// UserSignatureHandler manages saved signature assets for the authenticated user.
type UserSignatureHandler struct {
	svc *services.UserSignatureService
}

func NewUserSignatureHandler(svc *services.UserSignatureService) *UserSignatureHandler {
	return &UserSignatureHandler{svc: svc}
}

// ListMySignatures returns all saved signatures for the current user.
// GET /api/v1/me/signatures
func (h *UserSignatureHandler) ListMySignatures(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}
	userIDStr, _ := c.Get("user_id").(string)
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}

	sigs, err := h.svc.ListSignatures(tenantDB, userID)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to fetch signatures"))
	}
	return c.JSON(http.StatusOK, response.Success(sigs))
}

// SaveMySignature saves a new signature for the current user.
// POST /api/v1/me/signatures
func (h *UserSignatureHandler) SaveMySignature(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}
	userIDStr, _ := c.Get("user_id").(string)
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	tenantID := c.Get("tenantID").(string)

	var req services.SaveSignatureRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	sig, err := h.svc.SaveSignature(tenantDB, tenantID, userID, req)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}
	return c.JSON(http.StatusCreated, response.SuccessWithMessage("Signature saved", sig))
}

// SetDefaultSignature marks a specific signature as the default for the current user.
// PATCH /api/v1/me/signatures/:id/default
func (h *UserSignatureHandler) SetDefaultSignature(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}
	userIDStr, _ := c.Get("user_id").(string)
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid signature ID"))
	}

	if err := h.svc.SetDefault(tenantDB, userID, id); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}
	return c.JSON(http.StatusOK, response.SuccessWithMessage("Default signature updated", nil))
}

// DeleteMySignature removes a saved signature for the current user.
// DELETE /api/v1/me/signatures/:id
func (h *UserSignatureHandler) DeleteMySignature(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}
	userIDStr, _ := c.Get("user_id").(string)
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid signature ID"))
	}

	if err := h.svc.DeleteSignature(tenantDB, userID, id); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}
	return c.JSON(http.StatusOK, response.SuccessWithMessage("Signature deleted", nil))
}
