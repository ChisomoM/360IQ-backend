package models

import (
	"time"

	"github.com/google/uuid"
)

// SignatureRequestStatus represents the lifecycle state of a signature request.
type SignatureRequestStatus string

const (
	SignatureStatusPending  SignatureRequestStatus = "pending"
	SignatureStatusSigned   SignatureRequestStatus = "signed"
	SignatureStatusDeclined SignatureRequestStatus = "declined"
	SignatureStatusExpired  SignatureRequestStatus = "expired"
)

// SignatureRequest represents a request for a user to electronically sign a document.
type SignatureRequest struct {
	TenantBaseModel

	// The document being signed
	DocumentID uuid.UUID `json:"document_id" gorm:"type:uuid;index;not null"`
	Document   *Document `json:"document,omitempty" gorm:"foreignKey:DocumentID;constraint:OnDelete:CASCADE"`

	// Who is being asked to sign
	SignerID uuid.UUID `json:"signer_id" gorm:"type:uuid;index;not null"`
	Signer   *User     `json:"signer,omitempty" gorm:"foreignKey:SignerID;constraint:OnDelete:CASCADE"`

	// Who made the request
	RequestedByID uuid.UUID `json:"requested_by_id" gorm:"type:uuid;index;not null"`
	RequestedBy   *User     `json:"requested_by,omitempty" gorm:"foreignKey:RequestedByID;constraint:OnDelete:CASCADE"`

	// Lifecycle
	Status    SignatureRequestStatus `json:"status" gorm:"type:varchar(20);default:'pending';index"`
	Message   string                 `json:"message" gorm:"type:text"` // optional note to the signer
	ExpiresAt *time.Time             `json:"expires_at"`

	// Outcome
	SignedAt    *time.Time `json:"signed_at"`
	DeclinedAt  *time.Time `json:"declined_at"`
	DeclineNote string     `json:"decline_note" gorm:"type:text"`

	// Cryptographic proof — SHA-256 of (document_file_hash + signer_id + signed_at unix-timestamp).
	// Stored as hex. Provides tamper-evidence without requiring a full PKI stack.
	SignatureHash string `json:"signature_hash" gorm:"index"`

	// Ordering — when a document requires multiple sequential signers
	SignOrder int `json:"sign_order" gorm:"default:1"`

	// Reference to the DocumentVersion that contains the embedded signature
	SignedVersionID *uuid.UUID `json:"signed_version_id" gorm:"type:uuid;index"`

	// Position of the signature field as set by the requester (normalized 0-1 relative to page dimensions).
	// All five values are established at request-creation time so the signer knows exactly where to sign.
	SignaturePage int     `json:"signature_page" gorm:"default:1"`
	SignatureX    float64 `json:"signature_x" gorm:"default:0.0"`
	SignatureY    float64 `json:"signature_y" gorm:"default:0.0"`
	SignatureW    float64 `json:"signature_w" gorm:"default:0.25"` // width  as fraction of page width
	SignatureH    float64 `json:"signature_h" gorm:"default:0.05"` // height as fraction of page height
}
