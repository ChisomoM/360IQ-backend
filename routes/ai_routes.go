package routes

import (
	"backend/handlers"

	"github.com/labstack/echo/v4"
)

func (r *Router) setupAIRoutes(api *echo.Group, h *handlers.AIHandler) {
	docs := api.Group("/documents")
	docs.POST("/:id/summarize", h.SummarizeDocument)
	docs.POST("/:id/analyze", h.AnalyzeDocument)
	docs.GET("/:id/chart-data", h.GetDocumentChartData)
	docs.POST("/compare", h.CompareDocumentChartData)

	// AI group for non-document routes
	ai := api.Group("/ai")
	ai.POST("/chat", h.Chat)
	ai.POST("/predictive-analysis", h.GeneratePredictiveAnalysis)
}
