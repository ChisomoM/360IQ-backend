package calendar

import (
	"backend/handlers"

	"github.com/labstack/echo/v4"
)

// Handler defines the calendar module interface
type Handler interface {
	GoogleLogin(c echo.Context) error
	GoogleCallback(c echo.Context) error
	DisconnectGoogleCalendar(c echo.Context) error
	GetConnectionStatus(c echo.Context) error
}

// NewHandler creates a new calendar handler wrapping the legacy handler
func NewHandler(legacy *handlers.CalendarOAuthHandler) Handler {
	return &handler{legacy: legacy}
}
