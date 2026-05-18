package chat

import (
	"backend/handlers"

	"github.com/labstack/echo/v4"
)

// Handler defines the chat module interface
type Handler interface {
	Search(c echo.Context) error
	Details(c echo.Context) error
	AddToCalendar(c echo.Context) error
	CheckCalendarConnection(c echo.Context) error
}

// NewHandler creates a new chat handler wrapping the legacy handler
func NewHandler(legacy *handlers.ChatHandler) Handler {
	return &handler{legacy: legacy}
}
