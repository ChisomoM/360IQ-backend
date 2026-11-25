package models

import (
	"time"

	"github.com/google/uuid"
)

// OnboardingRequest represents the B2B corporate client onboarding details and lifecycle.
// A client must complete onboarding and pass the operations review before gaining access
// to sales pipeline, account-based marketing, and contract management features.
type OnboardingRequest struct {
	BaseModel
	TenantID string `json:"tenant_id" gorm:"uniqueIndex;not null"`

	// Company details
	CompanyName        string `json:"company_name" gorm:"not null"`
	CompanyType        string `json:"company_type" gorm:"not null"` // e.g., enterprise, agency, reseller, partner, vendor
	RegistrationNumber string `json:"registration_number" gorm:"not null"` // e.g. PACRA registration
	TaxNumber          string `json:"tax_number" gorm:"default:''"`        // e.g. ZRA TIN
	Location           string `json:"location" gorm:"type:text;not null"`
	District           string `json:"district" gorm:"not null"`
	Province           string `json:"province" gorm:"not null"`
	ContactEmail       string `json:"contact_email" gorm:"not null"`
	ContactPhone       string `json:"contact_phone" gorm:"not null"`
	CommercialLead     string `json:"commercial_lead" gorm:"default:''"` // CEO, MD, VP Sales, etc.

	// B2B CRM Domain-Specific configuration
	IndustryVerticals  string  `json:"industry_verticals" gorm:"type:text"` // JSON array of selected target verticals
	ExpectedPipeline   float64 `json:"expected_pipeline" gorm:"type:decimal(15,2);default:0.0"`
	SalesTeamSize      int     `json:"sales_team_size" gorm:"default:1"`
	IntegrationsConfig string  `json:"integrations_config" gorm:"type:text"` // JSON array of enabled integrations

	// Onboarding state
	State string `json:"state" gorm:"not null;default:'REGISTERED'"` // REGISTERED, SUBMITTED, UNDER_REVIEW, INFO_REQUESTED, APPROVED, REJECTED, ACTIVE, SUSPENDED, DEACTIVATED

	// Timeline
	SubmittedAt *time.Time `json:"submitted_at,omitempty"`
	ReviewedAt  *time.Time `json:"reviewed_at,omitempty"`

	// Review metadata
	ReviewedBy          *uuid.UUID `json:"reviewed_by,omitempty" gorm:"type:uuid"`
	ReviewNotes         string     `json:"review_notes" gorm:"type:text"`
	AdminNotes          string     `json:"admin_notes" gorm:"type:text"`
	InfoRequestedFields string     `json:"info_requested_fields" gorm:"type:text"` // JSON list of fields requested by reviewer

	// Associated documents
	Documents []OnboardingDocument `json:"documents,omitempty" gorm:"foreignKey:OnboardingRequestID"`
}

// OnboardingDocument holds metadata and file references for B2B CRM compliance documents.
type OnboardingDocument struct {
	BaseModel
	OnboardingRequestID uuid.UUID `json:"onboarding_request_id" gorm:"type:uuid;index;not null"`
	TenantID            string    `json:"tenant_id" gorm:"index;not null"`

	DocumentType string `json:"document_type" gorm:"not null"` // certificate_of_incorporation, tax_clearance_certificate, data_protection_policy, standard_nda, standard_contract_template, other
	FilePath     string `json:"file_path" gorm:"not null"`
	FileHash     string `json:"file_hash" gorm:"not null"` // SHA256 for integrity verification
	FileSize     int64  `json:"file_size" gorm:"not null"`

	VerificationStatus string `json:"verification_status" gorm:"not null;default:'PENDING'"` // PENDING, VERIFIED, REJECTED
	RejectionReason    string `json:"rejection_reason" gorm:"type:text"`
}

// OnboardingInvitation tracks secure, time-limited account setup tokens.
type OnboardingInvitation struct {
	BaseModel
	TenantID  string    `json:"tenant_id" gorm:"index;not null"`
	Email     string    `json:"email" gorm:"not null"`
	Token     string    `json:"token" gorm:"uniqueIndex;not null"`
	ExpiresAt time.Time `json:"expires_at" gorm:"not null"`
	Status    string    `json:"status" gorm:"not null;default:'PENDING_SIGNUP'"` // PENDING_SIGNUP, CLAIMED, EXPIRED, DISABLED
	// ClaimedUserID is the admin login this invitation created or set up. Approval
	// promotes this user, never someone who merely shares the email address.
	ClaimedUserID *uuid.UUID `json:"-" gorm:"type:uuid"`
}
