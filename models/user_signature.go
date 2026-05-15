package models

import "github.com/google/uuid"

// UserSignature stores a saved signature asset for a user so they can quickly
// apply it when asked to sign a document without drawing it every time.
//
// SignatureData is stored as a base64 PNG data URL ("data:image/png;base64,...").
// Drawn/typed signatures are small enough (~5-40 KB) to store inline.
type UserSignature struct {
	TenantBaseModel

	UserID uuid.UUID `json:"user_id" gorm:"type:uuid;index;not null"`
	User   *User     `json:"user,omitempty" gorm:"foreignKey:UserID"`

	// Label is a human-readable name, e.g. "My Signature" or "Initials".
	Label string `json:"label" gorm:"not null;default:'My Signature'"`

	// SignatureType describes how the signature was created.
	// Allowed values: draw | type | image
	SignatureType string `json:"signature_type" gorm:"not null;default:'draw'"`

	// SignatureData is the base64 PNG data URL of the signature image.
	SignatureData string `json:"signature_data" gorm:"type:text;not null"`

	// IsDefault marks the signature that should be pre-selected when signing.
	// Only one signature per user should have this set to true at a time —
	// enforced at the service layer (not a DB unique constraint to avoid
	// complexity on upserts).
	IsDefault bool `json:"is_default" gorm:"default:false;index"`
}
