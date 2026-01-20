package models

import (
	"github.com/google/uuid"
)

// Blog represents a blog post
type Blog struct {
	BaseModel
	Title      string    `json:"title" gorm:"not null"`
	Content    string    `json:"content" gorm:"type:text"`
	CoverImage string    `json:"cover_image"`
	Published  bool      `json:"published" gorm:"default:false"`
	AuthorID   uuid.UUID `json:"author_id" gorm:"type:uuid;column:created_by"`
	AuthorName string    `json:"author_name"`
}
