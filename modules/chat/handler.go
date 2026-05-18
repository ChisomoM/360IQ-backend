package chat

import (
	"backend/handlers"

	"github.com/labstack/echo/v4"
)

type handler struct {
	legacy *handlers.ChatHandler
}

var _ Handler = (*handler)(nil)

func (h *handler) Search(c echo.Context) error {
	return h.legacy.Search(c)
}

func (h *handler) Details(c echo.Context) error {
	return h.legacy.Details(c)
}

func (h *handler) AddToCalendar(c echo.Context) error {
	return h.legacy.AddToCalendar(c)
}

func (h *handler) CheckCalendarConnection(c echo.Context) error {
	return h.legacy.CheckCalendarConnection(c)
}
