package calendar

import (
	"backend/handlers"

	"github.com/labstack/echo/v4"
)

type handler struct {
	legacy *handlers.CalendarOAuthHandler
}

var _ Handler = (*handler)(nil)

func (h *handler) GoogleLogin(c echo.Context) error {
	return h.legacy.GoogleLogin(c)
}

func (h *handler) GoogleCallback(c echo.Context) error {
	return h.legacy.GoogleCallback(c)
}

func (h *handler) DisconnectGoogleCalendar(c echo.Context) error {
	return h.legacy.DisconnectGoogleCalendar(c)
}

func (h *handler) GetConnectionStatus(c echo.Context) error {
	return h.legacy.GetConnectionStatus(c)
}
