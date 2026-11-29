package models

import (
	"time"

	"github.com/google/uuid"
)

// DocumentFile caches the Anthropic Files API id of one document version, so
// the same version is uploaded once. Written by modules/docknow.
//
// The unique index on (tenant_id, document_id, version) is created by
// docknow.Migrate. FileHash is the hash the upload was made from; when the
// document's hash changes the row is replaced.
type DocumentFile struct {
	ID            uuid.UUID  `json:"id" gorm:"type:uuid;primaryKey"`
	TenantID      string     `json:"tenant_id" gorm:"not null;index"`
	DocumentID    uuid.UUID  `json:"document_id" gorm:"type:uuid;not null;index"`
	Version       int        `json:"version" gorm:"not null"`
	FileHash      string     `json:"file_hash" gorm:"not null;default:''"`
	FileID        string     `json:"file_id" gorm:"not null"`
	UploadedAt    time.Time  `json:"uploaded_at" gorm:"not null"`
	LastCheckedAt *time.Time `json:"last_checked_at"`
	// ExpiresAt is set if the provider reports an expiry. Files API files do not
	// expire on their own today, so it is normally nil.
	ExpiresAt *time.Time `json:"expires_at"`
}

func (DocumentFile) TableName() string { return "document_files" }
