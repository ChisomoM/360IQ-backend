package routes

import (
	"backend/handlers"
	"backend/middleware"

	"github.com/labstack/echo/v4"
)

func (r *Router) setupAIRoutes(api *echo.Group, h *handlers.AIHandler) {
	docs := api.Group("/documents")
	docs.POST("/:id/summarize", h.SummarizeDocument, middleware.RequirePermission("request_ai_insights"))
	docs.POST("/:id/analyze", h.AnalyzeDocument, middleware.RequirePermission("request_ai_insights"))
}
