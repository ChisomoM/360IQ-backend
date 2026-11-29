package routes

import (
	internalMiddleware "backend/middleware"
	"backend/modules/chat"

	"github.com/labstack/echo/v4"
)

// setupChatRoutes: search, details and add-to-calendar read document content or
// metadata, so they need documents.read here and the handlers/services apply the
// per-document visibility rules. calendar-status reads no document data and stays open
// to any signed-in user.
func (r *Router) setupChatRoutes(api *echo.Group, h chat.Handler) {
	readDocs := internalMiddleware.RequirePermission("documents.read")
	chat := api.Group("/chat")
	chat.POST("/search", h.Search, readDocs)
	chat.POST("/details", h.Details, readDocs)
	chat.POST("/add-to-calendar", h.AddToCalendar, readDocs)
	chat.GET("/calendar-status", h.CheckCalendarConnection)
}
