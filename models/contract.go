package models

import (
	"time"

	"github.com/google/uuid"
)

// Contract is the ContractIQ layer on a document: the document keeps its own
// storage, versions and access rules, and the contract adds the company it is
// with, the terms read from it and the key dates that follow from them.
type Contract struct {
	TenantBaseModel
	DocumentID uuid.UUID `json:"document_id" gorm:"type:uuid;not null;index"`
	AccountID  uuid.UUID `json:"account_id" gorm:"type:uuid;not null;index"` // the company the contract is with
	DealID     string    `json:"deal_id"`                                   // a deal reference, by id only
	DealRef    *uuid.UUID `json:"deal_ref" gorm:"type:uuid;index"`          // the linked deal (deals.id)
	Title      string    `json:"title"`
	CreatedBy  uuid.UUID `json:"created_by" gorm:"type:uuid;not null;index"`

	// Reading the file. Stage moves QUEUED > READING > READING_SCAN > EXTRACTING > CHECKING > DONE, or FAILED.
	Stage           string     `json:"stage" gorm:"not null;index"`
	StageError      string     `json:"stage_error"`      // a short reason code, never content
	ReadMethod      string     `json:"read_method"`      // TEXT | SCAN | MANUAL
	PageCount       int        `json:"page_count"`       // 0 when the file type has no pages
	DocumentVersion int        `json:"document_version"` // the document version that was read
	FileHash        string     `json:"file_hash"`        // SHA-256 of the file that was read
	Attempts        int        `json:"attempts"`
	StageStartedAt  *time.Time `json:"stage_started_at"`
	ReadFinishedAt  *time.Time `json:"read_finished_at"`

	// Key dates, recomputed whenever a term changes (confirmed values first, then AI values).
	StartDate      *time.Time `json:"start_date" gorm:"type:date"`
	EndDate        *time.Time `json:"end_date" gorm:"type:date"`
	NoticeDeadline *time.Time `json:"notice_deadline" gorm:"type:date"`
	NextKeyDate    *time.Time `json:"next_key_date" gorm:"type:date;index"`
	NextKeyKind    string     `json:"next_key_kind"`   // NOTICE | EXPIRY | START
	DatesConfirmed bool       `json:"dates_confirmed"` // every value the key dates rest on was confirmed by a person
	RenewalType    string     `json:"renewal_type"`    // AUTO | MANUAL | NONE | ""
}

// ContractSigner links a contract to a person who signed it.
type ContractSigner struct {
	TenantBaseModel
	ContractID uuid.UUID `json:"contract_id" gorm:"type:uuid;not null;index"`
	ContactID  uuid.UUID `json:"contact_id" gorm:"type:uuid;not null;index"`
}

// ContractTerm is one term of a contract: what the AI read, with the exact
// quote and where it was found, and what a person decided about it.
type ContractTerm struct {
	TenantBaseModel
	ContractID uuid.UUID `json:"contract_id" gorm:"type:uuid;not null;index"`
	Key        string    `json:"key" gorm:"not null;index"` // see modules/contracts/terms.go
	Source     string    `json:"source" gorm:"not null"`    // AI | USER

	AIValue         string  `json:"ai_value" gorm:"type:text"` // normalised, e.g. 2026-12-31, 90 days, ZMW 1250000.00
	Quote           string  `json:"quote" gorm:"type:text"`    // the words in the contract the value comes from
	Page            int     `json:"page"`                      // 1-based; 0 when the file has no pages
	Clause          string  `json:"clause"`                    // e.g. 12.1, or a heading
	Confidence      float64 `json:"confidence"`                // 0..1 after the server's checks
	Uncertain       bool    `json:"uncertain"`
	UncertainReason string  `json:"uncertain_reason"`
	QuoteFound      bool    `json:"quote_found"` // the quote was found in the text of the file

	Review     string     `json:"review" gorm:"not null;index"` // PENDING | CONFIRMED | EDITED | REJECTED
	UserValue  string     `json:"user_value" gorm:"type:text"`  // set when a person edited or entered the value
	ReviewedBy *uuid.UUID `json:"reviewed_by" gorm:"type:uuid"`
	ReviewedAt *time.Time `json:"reviewed_at"`
}

// ContractAlert is a reminder before a notice deadline or an expiry, for one person.
type ContractAlert struct {
	TenantBaseModel
	ContractID  uuid.UUID  `json:"contract_id" gorm:"type:uuid;not null;index"`
	UserID      uuid.UUID  `json:"user_id" gorm:"type:uuid;not null;index"`
	Kind        string     `json:"kind" gorm:"not null"`              // NOTICE | EXPIRY
	DueDate     time.Time  `json:"due_date" gorm:"type:date;not null"` // the date the alert is about
	LeadDays    int        `json:"lead_days"`                          // the reminder window it belongs to: 60, 30, 7 or 0 days before
	EmailedAt   *time.Time `json:"emailed_at"`
	EmailError  string     `json:"-"`
	EmailAttempts int      `json:"-" gorm:"not null;default:0"`
	ReadAt      *time.Time `json:"read_at"`
	Unconfirmed bool       `json:"unconfirmed"` // the date rests on an AI value nobody has confirmed yet
}

func (Contract) TableName() string       { return "contracts" }
func (ContractSigner) TableName() string { return "contract_signers" }
func (ContractTerm) TableName() string   { return "contract_terms" }
func (ContractAlert) TableName() string  { return "contract_alerts" }
