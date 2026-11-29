package handlers

import (
	"backend/models"
	"backend/pkg/response"
	"backend/services"
	"net/http"

	// "strconv"

	"github.com/labstack/echo/v4"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// ChatHandler handles chat endpoints for document search and actions
type ChatHandler struct {
	chatService *services.ChatService
	logger      *zap.SugaredLogger
}

// NewChatHandler creates a new chat handler
func NewChatHandler(chatService *services.ChatService, logger *zap.SugaredLogger) *ChatHandler {
	return &ChatHandler{
		chatService: chatService,
		logger:      logger,
	}
}

// loadActor loads the authenticated user from the tenant database, the same way
// the AI handlers do before calling CanAccessDocument.
func (h *ChatHandler) loadActor(c echo.Context, tenantDB *gorm.DB) (*models.User, bool) {
	userIDStr, ok := c.Get("user_id").(string)
	if !ok || userIDStr == "" {
		return nil, false
	}
	var actor models.User
	if err := tenantDB.First(&actor, "id = ?", userIDStr).Error; err != nil {
		return nil, false
	}
	return &actor, true
}

// SearchRequest represents a document search request
type SearchRequest struct {
	Query string `json:"query"`
	Limit int    `json:"limit,omitempty"`
}

// Search handles document search
// POST /api/v1/chat/search
func (h *ChatHandler) Search(c echo.Context) error {
	h.logger.Info("[ChatHandler] Search request received")

	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	var req SearchRequest
	if err := c.Bind(&req); err != nil {
		h.logger.Errorw("Failed to bind search request",
			"error", err.Error(),
		)
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request payload"))
	}

	if req.Query == "" {
		return c.JSON(http.StatusBadRequest, response.Error("Query cannot be empty"))
	}

	h.logger.Infow("Searching documents",
		"query", req.Query,
		"limit", req.Limit,
	)

	actor, ok := h.loadActor(c, tenantDB)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}

	// Perform search
	results, err := h.chatService.SearchDocuments(tenantDB, actor, req.Query, req.Limit)
	if err != nil {
		h.logger.Errorw("Search failed",
			"error", err.Error(),
			"query", req.Query,
		)
		return c.JSON(http.StatusInternalServerError, response.Error("Search failed"))
	}

	return c.JSON(http.StatusOK, response.Success(results))
}

// Details retrieves full document context
// POST /api/v1/chat/details
func (h *ChatHandler) Details(c echo.Context) error {
	h.logger.Info("[ChatHandler] Details request received")

	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	tenantID := c.Get("tenantID").(string)

	type DetailsRequest struct {
		DocumentID string `json:"document_id"`
	}

	var req DetailsRequest
	if err := c.Bind(&req); err != nil {
		h.logger.Errorw("Failed to bind details request",
			"error", err.Error(),
		)
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request payload"))
	}

	if req.DocumentID == "" {
		return c.JSON(http.StatusBadRequest, response.Error("Document ID is required"))
	}

	h.logger.Infow("Getting document details",
		"documentID", req.DocumentID,
	)

	actor, ok := h.loadActor(c, tenantDB)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}

	// Get document context
	details, err := h.chatService.GetDocumentContext(tenantDB, actor, req.DocumentID, tenantID)
	if err != nil {
		h.logger.Errorw("Failed to get document details",
			"error", err.Error(),
			"documentID", req.DocumentID,
		)
		return c.JSON(http.StatusNotFound, response.Error("Document not found"))
	}

	return c.JSON(http.StatusOK, response.Success(details))
}

// AddToCalendar adds a document to user's calendar
// POST /api/v1/chat/add-to-calendar
func (h *ChatHandler) AddToCalendar(c echo.Context) error {
	h.logger.Info("[ChatHandler] Add to calendar request received")

	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	tenantID := c.Get("tenantID").(string)
	userIDStr, ok := c.Get("user_id").(string)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("User not authenticated"))
	}

	var req services.AddToCalendarRequest
	if err := c.Bind(&req); err != nil {
		h.logger.Errorw("Failed to bind calendar request",
			"error", err.Error(),
		)
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request payload"))
	}

	if req.DocumentID == "" {
		return c.JSON(http.StatusBadRequest, response.Error("Document ID is required"))
	}

	h.logger.Infow("Adding document to calendar",
		"documentID", req.DocumentID,
		"userID", userIDStr,
	)

	// Get request context
	ctx := c.Request().Context()

	// Create calendar event
	result, err := h.chatService.AddDocumentToCalendar(
		tenantDB,
		ctx,
		userIDStr,
		tenantID,
		&req,
	)
	if err != nil {
		h.logger.Errorw("Failed to add to calendar",
			"error", err.Error(),
			"documentID", req.DocumentID,
		)
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to add to calendar"))
	}

	if !result.Success {
		return c.JSON(http.StatusBadRequest, response.Error(result.Message))
	}

	h.logger.Infow("Document added to calendar successfully",
		"eventID", result.EventID,
		"documentID", req.DocumentID,
	)

	return c.JSON(http.StatusOK, response.Success(result))
}

// CheckCalendarConnection checks if user has Google Calendar connected
// GET /api/v1/chat/calendar-status
func (h *ChatHandler) CheckCalendarConnection(c echo.Context) error {
	h.logger.Info("[ChatHandler] Check calendar status")

	// For now, return a simple status
	// This would be expanded to check actual connection
	hasCalendar := c.QueryParam("has_calendar") == "true"

	status := map[string]interface{}{
		"connected": hasCalendar,
		"provider":  "google_calendar",
	}

	return c.JSON(http.StatusOK, response.Success(status))
}
