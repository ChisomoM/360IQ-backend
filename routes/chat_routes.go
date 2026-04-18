package routes

import (
	"backend/handlers"

	"github.com/labstack/echo/v4"
)

func (r *Router) setupChatRoutes(api *echo.Group, h *handlers.ChatHandler) {
	chat := api.Group("/chat")
	chat.POST("/search", h.Search)
	chat.POST("/details", h.Details)
	chat.POST("/add-to-calendar", h.AddToCalendar)
	chat.GET("/calendar-status", h.CheckCalendarConnection)
}
