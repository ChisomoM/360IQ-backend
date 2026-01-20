package handlers

import (
	"backend/pkg/response"
	"backend/services"
	"net/http"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

type DocumentHandler struct {
	documentService *services.DocumentService
}

func NewDocumentHandler(documentService *services.DocumentService) *DocumentHandler {
	return &DocumentHandler{
		documentService: documentService,
	}
}

// ReviewDocument handles approving/rejecting a specific document
// POST /api/v1/users/:id/documents/review
func (h *DocumentHandler) ReviewDocument(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	userID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid user ID format"))
	}

	var req struct {
		DocumentType string `json:"document_type"` // nrc_front, nrc_back, signature
		Status       string `json:"status"`        // approved, rejected
		Comments     string `json:"comments"`
	}
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	reviewerID := uuid.Nil
	reviewerIDStr, ok := c.Get("user_id").(string)
	if ok {
		reviewerID, _ = uuid.Parse(reviewerIDStr)
	}

	if err := h.documentService.ReviewDocument(tenantDB, userID, req.DocumentType, req.Status, req.Comments, reviewerID); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to review document"))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Document review updated", nil))
}

// GetUserReviews returns document reviews for a specific user
// GET /api/v1/users/:id/documents/reviews
func (h *DocumentHandler) GetUserReviews(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	userID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid user ID format"))
	}
	reviews, err := h.documentService.GetUserDocumentReviews(tenantDB, userID)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to fetch document reviews"))
	}

	return c.JSON(http.StatusOK, response.Success(reviews))
}
