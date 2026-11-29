package models

import (
	"time"

	"github.com/google/uuid"
)

// Proposal is something an AI feature proposes (a research finding, a document
// assessment, a match, a suggested action) with the AI's own confidence. It has
// no effect until a person approves it. Confidence is advisory only: no code
// reads it to compute a score, tier, rank or decision.
//
// Ownership: Q3 (Wave 2) may add fields and indexes; renaming or removing
// fields goes through the lead.
type Proposal struct {
	TenantBaseModel
	Type        string     `json:"type" gorm:"not null;index"`   // registered proposal type, e.g. "research.person_role"
	Status      string     `json:"status" gorm:"not null;index"` // PROPOSED | APPROVED | DENIED | SUPERSEDED
	Feature     string     `json:"feature" gorm:"not null;index"`
	RunID       *uuid.UUID `json:"run_id" gorm:"type:uuid;index"`
	SubjectKind string     `json:"subject_kind" gorm:"index"` // ACCOUNT | CONTACT | DOCUMENT
	SubjectID   *uuid.UUID `json:"subject_id" gorm:"type:uuid;index"`
	Fingerprint string     `json:"-" gorm:"index"` // identity of the claim, used to merge duplicates and suppress denied ones

	Summary          string  `json:"summary"`                    // one line shown on the card
	Content          string  `json:"content" gorm:"type:jsonb"`  // JSON, type-specific, as the AI proposed it
	Confidence       float64 `json:"confidence"`                 // 0..1, the AI's own confidence
	ConfidenceReason string  `json:"confidence_reason"`          // short reason from the AI
	Evidence         string  `json:"evidence" gorm:"type:jsonb"` // JSON []proposals.Evidence
	Warnings         string  `json:"warnings" gorm:"type:jsonb"` // JSON []string from code validation
	Model            string  `json:"model"`

	Edited    string     `json:"edited" gorm:"type:jsonb"` // JSON reviewer's version, when edited
	DecidedBy *uuid.UUID `json:"decided_by" gorm:"type:uuid"`
	DecidedAt *time.Time `json:"decided_at"`
	Reason    string     `json:"reason"`     // reviewer's reason (required on deny)
	ExpiresAt *time.Time `json:"expires_at"` // denied proposal content is purged after this; the fingerprint stays

	// Added by Q3 (Wave 2).
	Band     string     `json:"band"`                       // LOW | MEDIUM | HIGH, from proposals.Band at creation
	EditedBy *uuid.UUID `json:"edited_by" gorm:"type:uuid"` // last reviewer who saved an edit
	EditedAt *time.Time `json:"edited_at"`
	PurgedAt *time.Time `json:"purged_at"` // set when denied content was cleared by proposals.Service.Purge
}

func (Proposal) TableName() string { return "proposals" }
