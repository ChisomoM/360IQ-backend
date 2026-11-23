package tenants

import (
	"backend/handlers"

	"github.com/labstack/echo/v4"
)

// Handler defines the tenants module interface
type Handler interface {
	LoginIQ360Admin(c echo.Context) error
	RefreshToken(c echo.Context) error
	Logout(c echo.Context) error
	Onboard(c echo.Context) error
	GetBranding(c echo.Context) error
	GetConfig(c echo.Context) error
	UpdateBranding(c echo.Context) error
	UploadLogo(c echo.Context) error
	ListClients(c echo.Context) error
	GetClient(c echo.Context) error
	GetClientAdmins(c echo.Context) error
	CreateClientAdmin(c echo.Context) error
	GetSettings(c echo.Context) error
	UpdateSettings(c echo.Context) error
}

// NewHandler creates a new tenants handler wrapping the legacy handler
func NewHandler(legacy *handlers.TenantHandler) Handler {
	return &handler{legacy: legacy}
}
