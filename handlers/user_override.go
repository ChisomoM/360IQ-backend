package handlers

import (
	"backend/pkg/response"
	"backend/services"
	"net/http"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

type UserOverrideHandler struct {
	overrideService *services.UserOverrideService
	permService     *services.PermissionService
}

func NewUserOverrideHandler(overrideService *services.UserOverrideService, permService *services.PermissionService) *UserOverrideHandler {
	return &UserOverrideHandler{
		overrideService: overrideService,
		permService:     permService,
	}
}

// CreateOverride creates or updates permission override for user
// POST /api/v1/admin/users/:userId/overrides
// Request body: { "permission_id": "uuid", "granted": true/false }
func (h *UserOverrideHandler) CreateOverride(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)
	userIDStr := c.Param("userId")

	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid user ID"))
	}

	var req struct {
		PermissionID uuid.UUID `json:"permission_id"`
		Granted      bool      `json:"granted"`
	}
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request payload"))
	}

	override, err := h.overrideService.CreateOverride(tenantDB, userID, req.PermissionID, req.Granted)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	return c.JSON(http.StatusCreated, response.SuccessWithMessage("Permission override created successfully", override))
}

// GetUserOverrides lists all overrides for user
// GET /api/v1/admin/users/:userId/overrides
func (h *UserOverrideHandler) GetUserOverrides(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)
	userIDStr := c.Param("userId")

	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid user ID"))
	}

	overrides, err := h.overrideService.GetUserOverrides(tenantDB, userID)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to fetch overrides"))
	}

	return c.JSON(http.StatusOK, response.Success(overrides))
}

// DeleteOverride deletes single override by ID
// DELETE /api/v1/admin/users/:userId/overrides/:overrideId
func (h *UserOverrideHandler) DeleteOverride(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)
	overrideIDStr := c.Param("overrideId")

	overrideID, err := uuid.Parse(overrideIDStr)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid override ID"))
	}

	if err := h.overrideService.DeleteOverride(tenantDB, overrideID); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to delete override"))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Override deleted successfully", nil))
}

// DeleteAllUserOverrides clears all overrides for user
// DELETE /api/v1/admin/users/:userId/overrides
func (h *UserOverrideHandler) DeleteAllUserOverrides(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)
	userIDStr := c.Param("userId")

	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid user ID"))
	}

	if err := h.overrideService.DeleteAllUserOverrides(tenantDB, userID); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to clear overrides"))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("All overrides cleared successfully", nil))
}
