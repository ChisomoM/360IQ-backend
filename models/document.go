package models

import (
	"time"

	"github.com/google/uuid"
)

// DocumentReview represents an administrative review of a user's document
type DocumentReview struct {
	BaseModel
	UserID       uuid.UUID  `json:"user_id" gorm:"type:uuid;index;not null"`
	DocumentType string     `json:"document_type" gorm:"not null"`         // nrc_front, nrc_back, signature
	Status       string     `json:"status" gorm:"default:'pending';index"` // pending, approved, rejected
	Comments     string     `json:"comments" gorm:"type:text"`
	ReviewerID   uuid.UUID  `json:"reviewer_id" gorm:"type:uuid"` // SuperAdmin or Admin User ID
	ReviewedAt   *time.Time `json:"reviewed_at"`
}
