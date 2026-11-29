package models

import (
	"time"

	"github.com/google/uuid"
)

// DocumentPage is the stored text of one page of one document version. It is
// written by modules/docknow.
//
// The table also has a generated tsvector column "search" (English text search
// configuration) with a GIN index, and a unique index on
// (tenant_id, document_id, version, page). Both are created by explicit SQL in
// docknow.Migrate, so the column is not a struct field and GORM never writes it.
//
// Rows are hard deleted (no deleted_at) so the unique index stays simple. Rows
// for older versions are kept, so quotes that cite an older version can still
// be checked.
type DocumentPage struct {
	ID         uuid.UUID `json:"id" gorm:"type:uuid;primaryKey"`
	TenantID   string    `json:"tenant_id" gorm:"not null;index"`
	DocumentID uuid.UUID `json:"document_id" gorm:"type:uuid;not null;index"`
	Version    int       `json:"version" gorm:"not null"`
	FileHash   string    `json:"file_hash" gorm:"not null;default:'';index"`
	Page       int       `json:"page" gorm:"not null"`
	Text       string    `json:"text" gorm:"column:text;type:text;not null;default:''"`
	// Method is how the page was read: "pdf_text" (typed PDF page), "native"
	// (Claude read a scanned page or an image), "pending" (scanned and not yet
	// read), "slides" (PowerPoint) or "text" (plain text and office files).
	Method    string    `json:"method" gorm:"not null;default:''"`
	CreatedAt time.Time `json:"created_at"`
}

func (DocumentPage) TableName() string { return "document_pages" }
