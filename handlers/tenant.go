package handlers

import (
	"backend/db"
	"backend/models"
	"backend/pkg/response"
	"backend/services"
	"net/http"

	"github.com/labstack/echo/v4"
)

type TenantHandler struct {
	tenantService    *services.TenantService
	AvecAdminService *services.AvecAdminService
}

func NewTenantHandler(ts *services.TenantService, sas *services.AvecAdminService) *TenantHandler {
	return &TenantHandler{
		tenantService:    ts,
		AvecAdminService: sas,
	}
}

// OnboardRequest defines the payload for creating a new union
type OnboardRequest struct {
	Name          string `json:"name" validate:"required"`
	DBName        string `json:"db_name" validate:"required"`
	Type          string `json:"type"`
	PrimaryColor  string `json:"primary_color"`
	AdminEmail    string `json:"admin_email" validate:"required,email"`
	AdminPassword string `json:"admin_password" validate:"required,min=8"`
}

// OnboardResponse returns tenant provisioning details for frontend
type OnboardResponse struct {
	TenantID string `json:"tenant_id"`
	DBName   string `json:"db_name"`
	Name     string `json:"name"`
}

// LoginAvecAdmin handles ControlHub AvecAdmin login
// POST /api/v1/controlhub/auth/login
func (h *TenantHandler) LoginAvecAdmin(c echo.Context) error {
	var req services.AvecAdminLoginRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request"))
	}

	metaDB := db.GetMetaDB()
	resp, err := h.AvecAdminService.LoginAvecAdmin(metaDB, req)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Invalid credentials"))
	}

	return c.JSON(http.StatusOK, response.Success(resp))
}

// Onboard handles new union setup
// POST /api/v1/tenants/onboard
func (h *TenantHandler) Onboard(c echo.Context) error {
	var req OnboardRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request"))
	}

	if err := h.tenantService.OnboardTenant(req.Name, req.DBName, req.Type, req.PrimaryColor, req.AdminEmail, req.AdminPassword); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	// Return tenant details so frontend knows which tenant DB to login to
	resp := OnboardResponse{
		TenantID: req.DBName,
		DBName:   req.DBName,
		Name:     req.Name,
	}

	return c.JSON(http.StatusCreated, response.SuccessWithMessage("Tenant onboarded successfully", resp))
}

// GetBranding returns the branding for the current tenant or specified tenant (for ControlHub)
// GET /api/v1/tenant/branding
// GET /api/v1/controlhub/clients/:id/branding
func (h *TenantHandler) GetBranding(c echo.Context) error {
	// Try to get ID from URL param first (ControlHub route)
	id := c.Param("id")

	// If not provided, get from context (tenant route)
	if id == "" {
		id = c.Get("tenantID").(string)
	}

	branding, err := h.tenantService.GetBranding(id)
	if err != nil {
		return c.JSON(http.StatusNotFound, response.Error("Branding not found"))
	}
	return c.JSON(http.StatusOK, response.Success(branding))
}

// GetConfig returns the complete tenant configuration (branding + settings)
// GET /api/v1/tenant/config
func (h *TenantHandler) GetConfig(c echo.Context) error {
	tenantID := c.Get("tenantID").(string)

	config, err := h.tenantService.GetConfig(tenantID)
	if err != nil {
		return c.JSON(http.StatusNotFound, response.Error("Config not found"))
	}
	return c.JSON(http.StatusOK, response.Success(config))
}

// UpdateBranding handles branding customization
// PATCH /api/v1/tenant/branding
// PATCH /api/v1/controlhub/clients/:id/branding
func (h *TenantHandler) UpdateBranding(c echo.Context) error {
	// Try to get ID from URL param first (ControlHub route)
	id := c.Param("id")

	// If not provided, get from context (tenant route)
	if id == "" {
		id = c.Get("tenantID").(string)
	}

	var branding models.TenantBranding
	if err := c.Bind(&branding); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid branding data"))
	}

	if err := h.tenantService.UpdateBranding(id, branding); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Branding updated", branding))
}

// =============== ControlHub Endpoints ===============

// ListClients returns all clients (tenants) visible to ControlHub
// GET /api/v1/controlhub/clients
func (h *TenantHandler) ListClients(c echo.Context) error {
	metaDB := db.GetMetaDB()
	clients, err := h.tenantService.ListClients(metaDB)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}
	return c.JSON(http.StatusOK, response.Success(clients))
}

// GetClient returns a single client by ID
// GET /api/v1/controlhub/clients/:id
func (h *TenantHandler) GetClient(c echo.Context) error {
	metaDB := db.GetMetaDB()
	id := c.Param("id")
	client, err := h.tenantService.GetClient(metaDB, id)
	if err != nil {
		return c.JSON(http.StatusNotFound, response.Error(err.Error()))
	}
	return c.JSON(http.StatusOK, response.Success(client))
}

// GetSettings returns client settings
// GET /api/v1/controlhub/clients/:id/settings
func (h *TenantHandler) GetSettings(c echo.Context) error {
	metaDB := db.GetMetaDB()
	id := c.Param("id")
	settings, err := h.tenantService.GetSettings(metaDB, id)
	if err != nil {
		return c.JSON(http.StatusNotFound, response.Error(err.Error()))
	}
	return c.JSON(http.StatusOK, response.Success(settings))
}

// UpdateSettings updates client settings
// PATCH /api/v1/controlhub/clients/:id/settings
func (h *TenantHandler) UpdateSettings(c echo.Context) error {
	metaDB := db.GetMetaDB()
	id := c.Param("id")

	var settings models.TenantSettings
	if err := c.Bind(&settings); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid settings"))
	}

	if err := h.tenantService.UpdateClientSettings(metaDB, id, settings); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Settings updated", settings))
}
