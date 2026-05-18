package ai

import (
	"backend/handlers"

	"github.com/labstack/echo/v4"
)

type handler struct {
	legacy *handlers.AIHandler
}

var _ Handler = (*handler)(nil)

func (h *handler) SummarizeDocument(c echo.Context) error {
	return h.legacy.SummarizeDocument(c)
}

func (h *handler) AnalyzeDocument(c echo.Context) error {
	return h.legacy.AnalyzeDocument(c)
}

func (h *handler) GetDocumentChartData(c echo.Context) error {
	return h.legacy.GetDocumentChartData(c)
}

func (h *handler) Chat(c echo.Context) error {
	return h.legacy.Chat(c)
}

func (h *handler) CompareDocumentChartData(c echo.Context) error {
	return h.legacy.CompareDocumentChartData(c)
}

func (h *handler) GeneratePredictiveAnalysis(c echo.Context) error {
	return h.legacy.GeneratePredictiveAnalysis(c)
}
