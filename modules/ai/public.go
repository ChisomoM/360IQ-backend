package ai

import (
	"backend/handlers"

	"github.com/labstack/echo/v4"
)

// Handler defines the ai module interface
type Handler interface {
	SummarizeDocument(c echo.Context) error
	AnalyzeDocument(c echo.Context) error
	GetDocumentChartData(c echo.Context) error
	Chat(c echo.Context) error
	CompareDocumentChartData(c echo.Context) error
	GeneratePredictiveAnalysis(c echo.Context) error
}

// NewHandler creates a new ai handler wrapping the legacy handler
func NewHandler(legacy *handlers.AIHandler) Handler {
	return &handler{legacy: legacy}
}
