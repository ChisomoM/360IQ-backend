package tenants

import (
	"backend/handlers"

	"github.com/labstack/echo/v4"
)

type handler struct {
	legacy *handlers.TenantHandler
}

var _ Handler = (*handler)(nil)

func (h *handler) LoginIQ360Admin(c echo.Context) error {
	return h.legacy.LoginIQ360Admin(c)
}

func (h *handler) RefreshToken(c echo.Context) error {
	return h.legacy.RefreshToken(c)
}

func (h *handler) Logout(c echo.Context) error {
	return h.legacy.Logout(c)
}

func (h *handler) Onboard(c echo.Context) error {
	return h.legacy.Onboard(c)
}

func (h *handler) GetBranding(c echo.Context) error {
	return h.legacy.GetBranding(c)
}

func (h *handler) GetConfig(c echo.Context) error {
	return h.legacy.GetConfig(c)
}

func (h *handler) UpdateBranding(c echo.Context) error {
	return h.legacy.UpdateBranding(c)
}

func (h *handler) UploadLogo(c echo.Context) error {
	return h.legacy.UploadLogo(c)
}

func (h *handler) ListClients(c echo.Context) error {
	return h.legacy.ListClients(c)
}

func (h *handler) GetClient(c echo.Context) error {
	return h.legacy.GetClient(c)
}

func (h *handler) GetClientAdmins(c echo.Context) error {
	return h.legacy.GetClientAdmins(c)
}

func (h *handler) CreateClientAdmin(c echo.Context) error {
	return h.legacy.CreateClientAdmin(c)
}

func (h *handler) GetSettings(c echo.Context) error {
	return h.legacy.GetSettings(c)
}

func (h *handler) UpdateSettings(c echo.Context) error {
	return h.legacy.UpdateSettings(c)
}
