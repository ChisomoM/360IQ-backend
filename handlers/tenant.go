package handlers

import (
	"backend/db"
	"backend/models"
	"backend/pkg/response"
	"backend/services"
	"encoding/json"
	"net/http"
	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
)

type TenantHandler struct {
	tenantService     *services.TenantService
	IQ360AdminService *services.IQ360AdminService
	uploadService     *services.UploadService
	metaBucket        string
}

// tenantClientResponse is the API response shape for a tenant — config is parsed from JSON string.
type tenantClientResponse struct {
	ID        string              `json:"id"`
	Name      string              `json:"name"`
	Status    string              `json:"status"`
	Type      string              `json:"type"`
	Config    models.TenantConfig `json:"config"`
	Features  string              `json:"features"`
	CreatedAt interface{}         `json:"created_at"`
	UpdatedAt interface{}         `json:"updated_at"`
}

func tenantToResponse(t *models.Tenant) tenantClientResponse {
	var cfg models.TenantConfig
	json.Unmarshal([]byte(t.Config), &cfg) //nolint:errcheck
	return tenantClientResponse{
		ID:        t.ID.String(),
		Name:      t.Name,
		Status:    t.Status,
		Type:      t.Type,
		Config:    cfg,
		Features:  t.Features,
		CreatedAt: t.CreatedAt,
		UpdatedAt: t.UpdatedAt,
	}
}

func NewTenantHandler(ts *services.TenantService, sas *services.IQ360AdminService, us *services.UploadService, metaBucket string) *TenantHandler {
	return &TenantHandler{
		tenantService:     ts,
		IQ360AdminService: sas,
		uploadService:     us,
		metaBucket:        metaBucket,
	}
}

// OnboardResponse returns tenant provisioning details for frontend
type OnboardResponse struct {
	TenantID string `json:"tenant_id"`
	Name     string `json:"name"`
}

// LoginIQ360Admin handles ControlHub IQ360Admin login (consolidated from ControlHubAuthHandler)
// POST /controlhub/auth/login
// POST /api/v1/controlhub/auth/login
func (h *TenantHandler) LoginIQ360Admin(c echo.Context) error {
	var req services.IQ360AdminLoginRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request"))
	}

	unifiedDB := db.GetDB() // EXEMPT: ControlHub — iq360_admins is platform-scoped, not tenant-scoped
	resp, err := h.IQ360AdminService.LoginIQ360Admin(unifiedDB, req)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Invalid credentials"))
	}

	return c.JSON(http.StatusOK, response.Success(resp))
}

// RefreshToken handles ControlHub token refresh (consolidated from ControlHubAuthHandler)
// POST /controlhub/auth/refresh
// POST /api/v1/controlhub/auth/refresh
func (h *TenantHandler) RefreshToken(c echo.Context) error {
	// TODO: Implement token refresh logic
	return c.JSON(http.StatusNotImplemented, response.Error("Token refresh not yet implemented"))
}

// Logout handles ControlHub logout (token invalidation) (consolidated from ControlHubAuthHandler)
// POST /controlhub/auth/logout
// POST /api/v1/controlhub/auth/logout
func (h *TenantHandler) Logout(c echo.Context) error {
	// For stateless JWT, logout is typically handled client-side
	// But you can implement token blacklisting here if needed
	return c.JSON(http.StatusOK, response.Success(map[string]string{
		"message": "Logged out successfully",
	}))
}

// Onboard handles new union setup
// POST /api/v1/tenants/onboard
func (h *TenantHandler) Onboard(c echo.Context) error {
	name := c.FormValue("name")
	tenantType := c.FormValue("type")
	primaryColor := c.FormValue("primary_color")
	secondaryColor := c.FormValue("secondary_color")
	accentColor := c.FormValue("accent_color")
	adminEmail := c.FormValue("admin_email")
	adminPassword := c.FormValue("admin_password")

	// Validate required fields
	if name == "" || adminEmail == "" || adminPassword == "" {
		return c.JSON(http.StatusBadRequest, response.Error("Missing required fields: name, admin_email, admin_password"))
	}

	// Generate a clean UUID-based tenant identifier
	tenantID := uuid.New().String()

	logoURL := ""
	file, header, err := c.Request().FormFile("logo")
	if err == nil {
		defer file.Close()
		if err := h.uploadService.ValidateFile(header); err == nil {
			logoPath, err := h.uploadService.UploadFile(file, header, h.metaBucket, "logos/tenants/"+tenantID)
			if err == nil {
				logoURL = logoPath // store path, not presigned URL
			}
		}
	}

	if err := h.tenantService.OnboardTenant(name, tenantID, tenantType, primaryColor, secondaryColor, accentColor, adminEmail, adminPassword, logoURL); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	resp := OnboardResponse{
		TenantID: tenantID,
		Name:     name,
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
	if branding.LogoURL != "" {
		branding.LogoURL = h.uploadService.FreshURL(h.metaBucket, branding.LogoURL)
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
	if config.Branding.LogoURL != "" {
		config.Branding.LogoURL = h.uploadService.FreshURL(h.metaBucket, config.Branding.LogoURL)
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

// UploadLogo handles tenant logo upload
// POST /api/v1/tenant/branding/logo
// POST /api/v1/controlhub/clients/:id/branding/logo
func (h *TenantHandler) UploadLogo(c echo.Context) error {
	// Try to get ID from URL param first (ControlHub route)
	id := c.Param("id")

	// If not provided, get from context (tenant route)
	if id == "" {
		id = c.Get("tenantID").(string)
	}

	// Parse file
	file, header, err := c.Request().FormFile("logo")
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Logo file is required"))
	}
	defer file.Close()

	// Validate file (check size, type)
	if err := h.uploadService.ValidateFile(header); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	// Upload to MinIO using tenant ID as bucket/folder
	logoPath, err := h.uploadService.UploadFile(file, header, h.metaBucket, "logos/tenants/"+id)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to upload logo: "+err.Error()))
	}

	// Store the object path (not a presigned URL) so fresh URLs are generated on read
	if err := h.tenantService.UpdateBrandingLogo(id, logoPath); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to update branding: "+err.Error()))
	}

	logoURL := h.uploadService.FreshURL(h.metaBucket, logoPath)
	return c.JSON(http.StatusOK, response.Success(map[string]string{"logo_url": logoURL}))
}

// ListClients returns all clients (tenants) visible to ControlHub
// GET /api/v1/controlhub/clients
func (h *TenantHandler) ListClients(c echo.Context) error {
	uDB := db.GetDB() // EXEMPT: ControlHub — listing tenants is platform-admin scope, intentionally cross-tenant
	clients, err := h.tenantService.ListClients(uDB)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}
	result := make([]tenantClientResponse, len(clients))
	for i := range clients {
		result[i] = tenantToResponse(&clients[i])
		if result[i].Config.Branding.LogoURL != "" {
			result[i].Config.Branding.LogoURL = h.uploadService.FreshURL(h.metaBucket, result[i].Config.Branding.LogoURL)
		}
	}
	return c.JSON(http.StatusOK, response.Success(result))
}

// GetClient returns a single client by ID
// GET /api/v1/controlhub/clients/:id
func (h *TenantHandler) GetClient(c echo.Context) error {
	uDB := db.GetDB() // EXEMPT: ControlHub — platform-admin lookup of any tenant by ID
	id := c.Param("id")
	client, err := h.tenantService.GetClient(uDB, id)
	if err != nil {
		return c.JSON(http.StatusNotFound, response.Error(err.Error()))
	}
	resp := tenantToResponse(client)
	if resp.Config.Branding.LogoURL != "" {
		resp.Config.Branding.LogoURL = h.uploadService.FreshURL(h.metaBucket, resp.Config.Branding.LogoURL)
	}
	return c.JSON(http.StatusOK, response.Success(resp))
}

// GetClientAdmins returns admin users for a tenant
// GET /api/v1/controlhub/clients/:id/admins
func (h *TenantHandler) GetClientAdmins(c echo.Context) error {
	uDB := db.GetDB() // EXEMPT: ControlHub — admin user listing for an arbitrary tenant
	id := c.Param("id")

	admins, err := h.tenantService.GetClientAdmins(uDB, id)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}
	return c.JSON(http.StatusOK, response.Success(admins))
}

// CreateClientAdmin creates a new admin user for a tenant
// POST /api/v1/controlhub/clients/:id/admins
func (h *TenantHandler) CreateClientAdmin(c echo.Context) error {
	uDB := db.GetDB() // EXEMPT: ControlHub — provisioning admin into target tenant; tenant_id is URL param, not caller's
	id := c.Param("id")

	var req struct {
		FirstName string `json:"first_name"`
		LastName  string `json:"last_name"`
		Identifier string `json:"identifier"`
		Password  string `json:"password"`
		RoleSlug  string `json:"role_slug"`
	}
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request"))
	}
	if req.Identifier == "" || req.Password == "" || req.FirstName == "" || req.LastName == "" {
		return c.JSON(http.StatusBadRequest, response.Error("first_name, last_name, email and password are required"))
	}

	user, err := h.tenantService.CreateClientAdmin(uDB, id, req.FirstName, req.LastName, req.Identifier, req.Password, req.RoleSlug)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}
	return c.JSON(http.StatusCreated, response.SuccessWithMessage("Administrator created", user))
}

// GetSettings returns client settings
// GET /api/v1/controlhub/clients/:id/settings
func (h *TenantHandler) GetSettings(c echo.Context) error {
	uDB := db.GetDB() // EXEMPT: ControlHub — platform-admin reading any tenant's settings
	id := c.Param("id")
	settings, err := h.tenantService.GetSettings(uDB, id)
	if err != nil {
		return c.JSON(http.StatusNotFound, response.Error(err.Error()))
	}
	return c.JSON(http.StatusOK, response.Success(settings))
}

// UpdateSettings updates client settings
// PATCH /api/v1/controlhub/clients/:id/settings
func (h *TenantHandler) UpdateSettings(c echo.Context) error {
	uDB := db.GetDB() // EXEMPT: ControlHub — platform-admin writing any tenant's settings
	id := c.Param("id")

	var settings models.TenantSettings
	if err := c.Bind(&settings); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid settings"))
	}

	if err := h.tenantService.UpdateClientSettings(uDB, id, settings); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Settings updated", settings))
}
