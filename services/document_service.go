package services

import (
	"backend/models"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type DocumentService struct {
}

func NewDocumentService() *DocumentService {
	return &DocumentService{}
}

// ReviewDocument updates the status of a specific document review
func (s *DocumentService) ReviewDocument(db *gorm.DB, userID uuid.UUID, docType, status, comments string, reviewerID uuid.UUID) error {
	now := time.Now()
	review := models.DocumentReview{
		UserID:       userID,
		DocumentType: docType,
		Status:       status,
		Comments:     comments,
		ReviewerID:   reviewerID,
		ReviewedAt:   &now,
	}

	// Use Upsert logic based on UserID and DocumentType
	var existing models.DocumentReview
	if err := db.Where("user_id = ? AND document_type = ?", userID, docType).First(&existing).Error; err == nil {
		// Update existing
		return db.Model(&existing).Updates(review).Error
	}

	// Create new
	return db.Create(&review).Error
}

// GetUserDocumentReviews returns all document reviews for a user
func (s *DocumentService) GetUserDocumentReviews(db *gorm.DB, userID uuid.UUID) ([]models.DocumentReview, error) {
	var reviews []models.DocumentReview
	if err := db.Where("user_id = ?", userID).Find(&reviews).Error; err != nil {
		return nil, err
	}
	return reviews, nil
}
