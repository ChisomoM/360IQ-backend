package handlers

import (
	"backend/models"
	"backend/pkg/response"
	"backend/services"
	"net/http"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

// AIHandler exposes document AI-intelligence endpoints (summarize, analyze).
type AIHandler struct {
	documentService   *services.DocumentService
	extractionService *services.ExtractionService
	aiService         *services.AIService
}

func NewAIHandler(
	documentService *services.DocumentService,
	extractionService *services.ExtractionService,
	aiService *services.AIService,
) *AIHandler {
	return &AIHandler{
		documentService:   documentService,
		extractionService: extractionService,
		aiService:         aiService,
	}
}

// SummarizeDocument extracts text from a stored document and returns an AI-generated summary.
// POST /api/v1/documents/:id/summarize
func (h *AIHandler) SummarizeDocument(c echo.Context) error {
	if h.aiService == nil {
		return c.JSON(http.StatusServiceUnavailable, response.Error("AI service is not configured — set OPENAI_API_KEY in .env"))
	}

	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	tenantID := c.Get("tenantID").(string)

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid document ID"))
	}

	// Load actor for visibility enforcement
	var actor models.User
	userIDStr, _ := c.Get("user_id").(string)
	if err := tenantDB.Preload("Role").First(&actor, "id = ?", userIDStr).Error; err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}

	doc, err := h.documentService.GetDocument(tenantDB, id, nil)
	if err != nil {
		return c.JSON(http.StatusNotFound, response.Error("Document not found"))
	}

	if !services.CanAccessDocument(&actor, doc) {
		return c.JSON(http.StatusForbidden, response.Error("You do not have permission to access this document"))
	}

	text, err := h.extractionService.ExtractText(tenantID, doc.FilePath)
	if err != nil {
		return c.JSON(http.StatusUnprocessableEntity, response.Error("Could not extract text: "+err.Error()))
	}
	if len(text) < 10 {
		return c.JSON(http.StatusUnprocessableEntity, response.Error("Document has insufficient text content for analysis"))
	}

	summary, err := h.aiService.Summarize(c.Request().Context(), text, doc.Title, doc.DocumentType)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("AI summarization failed: "+err.Error()))
	}

	return c.JSON(http.StatusOK, response.Success(summary))
}

// AnalyzeDocument extracts text from a stored document and returns deep AI insights.
// POST /api/v1/documents/:id/analyze
func (h *AIHandler) AnalyzeDocument(c echo.Context) error {
	if h.aiService == nil {
		return c.JSON(http.StatusServiceUnavailable, response.Error("AI service is not configured — set OPENAI_API_KEY in .env"))
	}

	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	tenantID := c.Get("tenantID").(string)

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid document ID"))
	}

	var actor models.User
	userIDStr, _ := c.Get("user_id").(string)
	if err := tenantDB.Preload("Role").First(&actor, "id = ?", userIDStr).Error; err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}

	doc, err := h.documentService.GetDocument(tenantDB, id, nil)
	if err != nil {
		return c.JSON(http.StatusNotFound, response.Error("Document not found"))
	}

	if !services.CanAccessDocument(&actor, doc) {
		return c.JSON(http.StatusForbidden, response.Error("You do not have permission to access this document"))
	}

	text, err := h.extractionService.ExtractText(tenantID, doc.FilePath)
	if err != nil {
		return c.JSON(http.StatusUnprocessableEntity, response.Error("Could not extract text: "+err.Error()))
	}
	if len(text) < 10 {
		return c.JSON(http.StatusUnprocessableEntity, response.Error("Document has insufficient text content for analysis"))
	}

	analysis, err := h.aiService.Analyze(c.Request().Context(), text, doc.Title, doc.DocumentType)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("AI analysis failed: "+err.Error()))
	}

	return c.JSON(http.StatusOK, response.Success(analysis))
}
