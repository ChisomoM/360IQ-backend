package models

import (
	"time"

	"github.com/google/uuid"
)

// Capture is one lead capture (CaptureIQ): a form, a business card photo, a
// voice debrief or a quick note. AI captures wait in the review inbox and
// reach person/company profiles only when a user confirms them.
type Capture struct {
	TenantBaseModel
	CreatedBy   uuid.UUID `json:"created_by" gorm:"type:uuid;not null;index"`
	ClientKey   string    `json:"-" gorm:"index"` // client-generated id that makes create calls idempotent
	ContentHash string    `json:"-"`              // what the client key was first used for
	Method      string    `json:"method" gorm:"not null"`
	Status      string    `json:"status" gorm:"not null;index"`
	EventName   string    `json:"event_name"`
	Dictated    bool      `json:"dictated"`
	TZOffset    int       `json:"-"` // minutes east of UTC of the capturing browser, for timeline times

	RawText    string `json:"-" gorm:"type:text"` // typed note text, or the transcript of a voice debrief
	Segments   string `json:"-" gorm:"type:text"` // JSON transcript segments with timestamps
	Extraction string `json:"-" gorm:"type:text"` // JSON, what the AI proposed
	Review     string `json:"-" gorm:"type:text"` // JSON, the reviewer's saved draft edits

	AIStatus   string `json:"ai_status"` // NONE | OK | FAILED | UNAVAILABLE
	AIError    string `json:"ai_error"`  // short reason code only, never content
	AIAttempts int    `json:"ai_attempts"`

	MediaKind           string     `json:"media_kind"` // "" | IMAGE | AUDIO
	MediaKey            string     `json:"-"`
	MediaMIME           string     `json:"media_mime"`
	MediaSize           int64      `json:"media_size"`
	MediaDeleteAfter    *time.Time `json:"-" gorm:"index"` // audio is removed at the latest by this time
	MediaDeletedAt      *time.Time `json:"media_deleted_at"`
	MediaDeleteAttempts int        `json:"-"`

	ConfirmedAt *time.Time `json:"confirmed_at"`
	ConfirmedBy *uuid.UUID `json:"confirmed_by" gorm:"type:uuid"`
	RejectedAt  *time.Time `json:"rejected_at"`
	RejectedBy  *uuid.UUID `json:"rejected_by" gorm:"type:uuid"`
	ContactID   *uuid.UUID `json:"contact_id" gorm:"type:uuid;index"`
	AccountID   *uuid.UUID `json:"account_id" gorm:"type:uuid;index"`
	Result      string     `json:"-" gorm:"type:text"` // JSON, stored so a repeated confirm returns the same answer
}

// Where a LeadSignal came from.
const (
	SignalOriginCapture  = "CAPTURE"
	SignalOriginResearch = "RESEARCH"
	SignalOriginDocument = "DOCUMENT"
	SignalOriginContract = "CONTRACT"
	SignalOriginDeal     = "DEAL"
)

// LeadSignal is one confirmed fact from a capture or a contract, research finding or document, kept with
// everything ValueIQ needs later: what, how sure, where from, how far to trust
// it, when, and about whom. OriginKind and OriginID say where it came from;
// CaptureID or ContractID is also set when the origin is a capture or a contract.
type LeadSignal struct {
	TenantBaseModel
	CaptureID    *uuid.UUID `json:"capture_id" gorm:"type:uuid"`         // set only for signals that came from a capture
	OriginKind   string     `json:"origin_kind" gorm:"not null;index"` // SignalOriginCapture | SignalOriginResearch | SignalOriginDocument | SignalOriginContract
	OriginID     uuid.UUID  `json:"origin_id" gorm:"type:uuid;not null"`
	ContractID   *uuid.UUID `json:"contract_id" gorm:"type:uuid;index"` // set only for signals that came from a contract
	ItemID       string     `json:"item_id" gorm:"not null"`            // field id within the origin; unique per (tenant_id, origin_kind, origin_id, item_id), see modules/captures/migrate.go
	SignalType   string     `json:"signal_type" gorm:"not null;index"`                                   // PERSON_DETAIL | COMPANY_DETAIL | NEED | BUDGET | TIMELINE | CONNECTION | NEXT_STEP | NOTE
	Field        string     `json:"field" gorm:"not null"`                                               // capture key, e.g. person_email
	ProfileField string     `json:"profile_field"`                                                       // profile field it was applied to, if any
	Value        string     `json:"value" gorm:"type:text"`
	SourceType   string     `json:"source_type" gorm:"not null"` // FORM | CARD | VOICE | NOTE | CONTRACT
	Category     string     `json:"category"`                    // contract signals: FINANCIAL | LONGEVITY | STRATEGIC | RISK
	CurrentUntil *time.Time `json:"current_until"`               // contract signals do not decay before this date (the contract end)
	SourceTrust  float64    `json:"source_trust"`                // 0..1, see modules/captures/trust.go
	TrustBasis   string     `json:"trust_basis"`                 // USER_ENTERED | USER_EDITED | USER_CONFIRMED_AI
	AIConfidence *float64   `json:"ai_confidence"`               // the model's own confidence, when AI produced the value
	Origin       string     `json:"origin"`                      // "said at 0:12", "card, top line"
	LeadSource   string     `json:"lead_source"`                 // event name
	CapturedAt   time.Time  `json:"captured_at" gorm:"index"`
	ConfirmedAt  time.Time  `json:"confirmed_at"`
	ConfirmedBy  uuid.UUID  `json:"confirmed_by" gorm:"type:uuid"`
	ContactID    *uuid.UUID `json:"contact_id" gorm:"type:uuid;index"`
	AccountID    *uuid.UUID `json:"account_id" gorm:"type:uuid;index"`
}
