package handlers

import (
	"backend/models"
	"backend/pkg/response"
	"backend/services"
	"net/http"

	"github.com/labstack/echo/v4"
)

type TenantHandler struct {
	tenantService *services.TenantService
}

func NewTenantHandler(ts *services.TenantService) *TenantHandler {
	return &TenantHandler{
		tenantService: ts,
	}
}

// OnboardRequest defines the payload for creating a new union
type OnboardRequest struct {
	Name          string `json:"name" validate:"required"`
	DBName        string `json:"db_name" validate:"required"`
	AdminEmail    string `json:"admin_email" validate:"required,email"`
	AdminPassword string `json:"admin_password" validate:"required,min=8"`
}

// Onboard handles new union setup
// POST /api/v1/tenants/onboard
func (h *TenantHandler) Onboard(c echo.Context) error {
	var req OnboardRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request"))
	}

	if err := h.tenantService.OnboardTenant(req.Name, req.DBName, req.AdminEmail, req.AdminPassword); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusCreated, response.SuccessWithMessage("Tenant onboarded successfully", nil))
}

// GetBranding returns the branding for the current tenant
// GET /api/v1/tenant/branding
func (h *TenantHandler) GetBranding(c echo.Context) error {
	tenantID := c.Get("tenantID").(string)
	branding, err := h.tenantService.GetBranding(tenantID)
	if err != nil {
		return c.JSON(http.StatusNotFound, response.Error("Branding not found"))
	}
	return c.JSON(http.StatusOK, response.Success(branding))
}

// UpdateBranding handles branding customization
// PATCH /api/v1/tenant/branding
func (h *TenantHandler) UpdateBranding(c echo.Context) error {
	tenantID := c.Get("tenantID").(string)

	var branding models.TenantBranding
	if err := c.Bind(&branding); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid branding data"))
	}

	if err := h.tenantService.UpdateBranding(tenantID, branding); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Branding updated", branding))
}
