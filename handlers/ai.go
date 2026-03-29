package handlers

import (
	"backend/models"
	"backend/pkg/response"
	"backend/services"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"strings"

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

// GetDocumentChartData extracts structured tabular data from a spreadsheet document
// (.xlsx, .xls, .csv) and returns it as sheet/column/row JSON ready for chart rendering.
// GET /api/v1/documents/:id/chart-data
func (h *AIHandler) GetDocumentChartData(c echo.Context) error {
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

	// Validate file type — only spreadsheets produce chart-able data
	ext := strings.ToLower(filepath.Ext(doc.FileName))
	if ext != ".xlsx" && ext != ".xls" && ext != ".csv" {
		return c.JSON(http.StatusUnprocessableEntity, response.Error(
			fmt.Sprintf("Chart data extraction is only supported for spreadsheet files (.xlsx, .xls, .csv); this document is %s", ext),
		))
	}

	data, err := h.extractionService.ExtractTableData(tenantID, doc.FilePath)
	if err != nil {
		return c.JSON(http.StatusUnprocessableEntity, response.Error("Could not extract spreadsheet data: "+err.Error()))
	}

	// Optional: filter to a single sheet via ?sheet=<name>
	if sheetName := c.QueryParam("sheet"); sheetName != "" {
		for _, s := range data.Sheets {
			if s.Name == sheetName {
				return c.JSON(http.StatusOK, response.Success(&services.SpreadsheetData{
					Sheets: []services.SheetData{s},
				}))
			}
		}
		return c.JSON(http.StatusNotFound, response.Error(fmt.Sprintf("Sheet %q not found in document", sheetName)))
	}

	return c.JSON(http.StatusOK, response.Success(data))
}

// Chat handles conversational AI requests for document-aware chatting.
// POST /api/v1/ai/chat
func (h *AIHandler) Chat(c echo.Context) error {
	log.Printf("[Chat] Handler reached. aiService nil? %v", h.aiService == nil)
	if h.aiService == nil {
		return c.JSON(http.StatusServiceUnavailable, response.Error("AI service is not configured"))
	}

	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	var req struct {
		Message  string                   `json:"message"`
		History  []map[string]string      `json:"history"`
	}
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request payload"))
	}

	if req.Message == "" {
		return c.JSON(http.StatusBadRequest, response.Error("Message cannot be empty"))
	}
	log.Printf("[Chat] Message=%q historyLen=%d", req.Message, len(req.History))

	// Call the AI chat service
	reply, err := h.aiService.Chat(c.Request().Context(), req.Message, req.History)
	if err != nil {
		log.Printf("[Chat] aiService.Chat error: %v", err)
		return c.JSON(http.StatusInternalServerError, response.Error("AI chat failed: "+err.Error()))
	}
	log.Printf("[Chat] Reply len=%d", len(reply))

	return c.JSON(http.StatusOK, response.Success(map[string]string{
		"message": reply,
	}))
}
// CompareDocumentChartData fetches and aligns tabular data from multiple spreadsheet
// documents for side-by-side comparison. Returns shared columns and per-document row series.
// POST /api/v1/documents/compare
func (h *AIHandler) CompareDocumentChartData(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	tenantID := c.Get("tenantID").(string)

	var req struct {
		DocumentIDs []string `json:"document_ids"`
	}
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request payload"))
	}
	if len(req.DocumentIDs) < 2 {
		return c.JSON(http.StatusBadRequest, response.Error("At least 2 document IDs are required"))
	}
	if len(req.DocumentIDs) > 4 {
		return c.JSON(http.StatusBadRequest, response.Error("Comparison is limited to 4 documents"))
	}

	var actor models.User
	userIDStr, _ := c.Get("user_id").(string)
	if err := tenantDB.Preload("Role").First(&actor, "id = ?", userIDStr).Error; err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}

	docs := make([]models.Document, 0, len(req.DocumentIDs))
	for _, idStr := range req.DocumentIDs {
		id, err := uuid.Parse(idStr)
		if err != nil {
			return c.JSON(http.StatusBadRequest, response.Error("Invalid document ID: "+idStr))
		}
		doc, err := h.documentService.GetDocument(tenantDB, id, nil)
		if err != nil {
			return c.JSON(http.StatusNotFound, response.Error("Document not found: "+idStr))
		}
		if !services.CanAccessDocument(&actor, doc) {
			return c.JSON(http.StatusForbidden, response.Error("Forbidden: no access to document "+idStr))
		}
		ext := strings.ToLower(filepath.Ext(doc.FileName))
		if ext != ".xlsx" && ext != ".xls" && ext != ".csv" {
			return c.JSON(http.StatusUnprocessableEntity, response.Error(
				fmt.Sprintf("Document %q is not a spreadsheet (got %s)", doc.Title, ext),
			))
		}
		docs = append(docs, *doc)
	}

	data, err := h.extractionService.CompareDocuments(tenantID, docs)
	if err != nil {
		return c.JSON(http.StatusUnprocessableEntity, response.Error("Comparison failed: "+err.Error()))
	}

	return c.JSON(http.StatusOK, response.Success(data))
}
