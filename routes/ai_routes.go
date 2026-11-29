package routes

import (
	internalMiddleware "backend/middleware"
	"backend/modules/ai"

	"github.com/labstack/echo/v4"
)

// AI routes need documents.read. docs/AI_AND_DOCUMENTS.md names request_ai_insights,
// but that code is not in the permission catalogue (db/seed_rbac.go), so requiring it
// would lock out everyone except super_admin. Per-document visibility is still
// enforced in the handlers.
func (r *Router) setupAIRoutes(api *echo.Group, h ai.Handler) {
	readDocs := internalMiddleware.RequirePermission("documents.read")

	docs := api.Group("/documents")
	docs.POST("/:id/summarize", h.SummarizeDocument, readDocs)
	docs.POST("/:id/analyze", h.AnalyzeDocument, readDocs)
	docs.GET("/:id/chart-data", h.GetDocumentChartData, readDocs)
	docs.POST("/compare", h.CompareDocumentChartData, readDocs)

	// AI group for non-document routes
	ai := api.Group("/ai")
	ai.POST("/chat", h.Chat, readDocs)
	ai.POST("/predictive-analysis", h.GeneratePredictiveAnalysis, readDocs)
}
