package models

import (
	"time"

	"github.com/google/uuid"
)

// Deal is one opportunity with one company (see docs/DEALS_API.md). The main
// contact is the committee member marked IsMain; the contract link is
// contracts.deal_ref.
type Deal struct {
	TenantBaseModel
	Reference         string     `json:"reference" gorm:"not null"` // DEAL-1001, unique per tenant
	Title             string     `json:"title" gorm:"not null"`
	AccountID         uuid.UUID  `json:"account_id" gorm:"type:uuid;not null;index"`
	OwnerID           uuid.UUID  `json:"owner_id" gorm:"type:uuid;not null;index"`
	DepartmentID      *uuid.UUID `json:"department_id" gorm:"type:uuid;index"` // the owner's department, for scoping
	StageID           uuid.UUID  `json:"stage_id" gorm:"type:uuid;not null;index"`
	StageEnteredAt    time.Time  `json:"stage_entered_at" gorm:"not null"`
	AmountMinor       *int64     `json:"amount_minor"` // minor units (ngwee, cents); nil when unknown
	Currency          string     `json:"currency" gorm:"not null;default:'ZMW'"`
	ExpectedCloseDate *time.Time `json:"expected_close_date" gorm:"type:date;index"`
	CloseDate         *time.Time `json:"close_date" gorm:"type:date"`
	NextStep          string     `json:"next_step" gorm:"type:text"`
	NextStepDate      *time.Time `json:"next_step_date" gorm:"type:date;index"`
	Competitors       string     `json:"competitors" gorm:"type:text;default:'[]'"` // JSON array
	LossReasonID      *uuid.UUID `json:"loss_reason_id" gorm:"type:uuid"`
	LossNote          string     `json:"loss_note" gorm:"type:text"`
	Source            string     `json:"source" gorm:"not null"` // COMPANY | CAPTURE | TRAJECTORY | BOARD | MANUAL
	LeadCaptureID     *uuid.UUID `json:"lead_capture_id" gorm:"type:uuid;index"`
	LeadSource        string     `json:"lead_source"`
	ExternalRef       string     `json:"external_ref"` // the id in an old CRM or spreadsheet, unique per tenant when set
	ClientKey         string     `json:"-"`            // makes create calls from a flaky network idempotent
	CreatedBy         uuid.UUID  `json:"created_by" gorm:"type:uuid;not null"`
}

// DealAccess is what one person may know about a deal. Other modules
// (ContractIQ, CaptureIQ) ask for it through a small interface of their own,
// which modules/deals implements and main wires in, so they never import the
// deals module or read its tables.
type DealAccess struct {
	ID        uuid.UUID
	Reference string // DEAL-1001: shown even to people who may not open the deal
	// The fields below are set only when Visible.
	Visible      bool
	Title        string
	AccountID    uuid.UUID
	ValueVisible bool // may see the amount (deals.view_value)
}

// MaskedAmount replaces a deal amount for people who may not see values.
const MaskedAmount = "•••••"

// DealContact is one person on a deal's buying committee.
type DealContact struct {
	TenantBaseModel
	DealID    uuid.UUID `json:"deal_id" gorm:"type:uuid;not null;index"`
	ContactID uuid.UUID `json:"contact_id" gorm:"type:uuid;not null;index"`
	Role      string    `json:"role" gorm:"not null"` // a profiles.BuyingRoleValues value
	IsMain    bool      `json:"is_main" gorm:"not null;default:false"`
	AddedBy   uuid.UUID `json:"added_by" gorm:"type:uuid"`
}

// DealStage is one configured stage of a tenant's pipeline.
type DealStage struct {
	TenantBaseModel
	Key            string `json:"key" gorm:"not null"`
	Name           string `json:"name" gorm:"not null"`
	Kind           string `json:"kind" gorm:"not null"` // OPEN | WON | LOST
	Position       int    `json:"position" gorm:"not null"`
	RequiredFields string `json:"required_fields" gorm:"type:text;default:'[]'"` // JSON array of gate field codes
	Probability    *int   `json:"probability"`
	ExpectedDays   *int   `json:"expected_days"` // a deal longer than this in the stage is stuck
}

// DealStageChange is one entry of a deal's stage history. Rows are only ever added.
type DealStageChange struct {
	TenantBaseModel
	DealID          uuid.UUID  `json:"deal_id" gorm:"type:uuid;not null;index"`
	FromStageID     *uuid.UUID `json:"from_stage_id" gorm:"type:uuid"`
	ToStageID       uuid.UUID  `json:"to_stage_id" gorm:"type:uuid;not null;index"`
	FromStageName   string     `json:"from_stage_name"`
	ToStageName     string     `json:"to_stage_name" gorm:"not null"`
	ToStageKind     string     `json:"to_stage_kind" gorm:"not null"`
	MovedBy         uuid.UUID  `json:"moved_by" gorm:"type:uuid"`
	MovedAt         time.Time  `json:"moved_at" gorm:"not null;index"`
	AmountMinor     *int64     `json:"amount_minor"`
	Currency        string     `json:"currency"`
	Rate            *float64   `json:"rate" gorm:"type:numeric(20,8)"` // rate used for BaseAmountMinor: close date for closed deals, move day otherwise
	BaseAmountMinor *int64     `json:"base_amount_minor"`
	System          bool       `json:"system" gorm:"not null;default:false"` // moved by the system (a stage was removed)
	Note            string     `json:"note" gorm:"type:text"`
	Override        bool       `json:"override" gorm:"not null;default:false"`
	OverrideReason  string     `json:"override_reason" gorm:"type:text"`
	MissingFields   string     `json:"missing_fields" gorm:"type:text;default:'[]'"`
}

// DealLossReason is one entry of a tenant's list of loss reasons.
type DealLossReason struct {
	TenantBaseModel
	Label    string `json:"label" gorm:"not null"`
	Position int    `json:"position" gorm:"not null"`
	Archived bool   `json:"archived" gorm:"not null;default:false"`
}

// DealSettings holds a tenant's deal settings.
type DealSettings struct {
	TenantBaseModel
	BaseCurrency string `json:"base_currency" gorm:"not null;default:'ZMW'"`
	NextNumber   int64  `json:"-" gorm:"not null;default:1001"` // the next deal reference number
}

// CurrencyRate is a hand-entered exchange rate: 1 unit of Currency is Rate units of
// the base currency, from EffectiveDate on.
type CurrencyRate struct {
	TenantBaseModel
	Currency      string    `json:"currency" gorm:"not null"`
	Rate          float64   `json:"rate" gorm:"type:numeric(20,8);not null"`
	EffectiveDate time.Time `json:"effective_date" gorm:"type:date;not null"`
	SetBy         uuid.UUID `json:"set_by" gorm:"type:uuid"`
}

// DealAnswer is a qualification answer (budget, need, timeline) on a deal.
// The table exists so answers can be attached later; nothing writes it yet.
type DealAnswer struct {
	TenantBaseModel
	DealID     uuid.UUID  `json:"deal_id" gorm:"type:uuid;not null;index"`
	Key        string     `json:"key" gorm:"not null"` // BUDGET | NEED | TIMELINE | ...
	Value      string     `json:"value" gorm:"type:text"`
	Source     string     `json:"source"`
	AnsweredBy *uuid.UUID `json:"answered_by" gorm:"type:uuid"`
	AnsweredAt time.Time  `json:"answered_at"`
}

func (Deal) TableName() string            { return "deals" }
func (DealContact) TableName() string     { return "deal_contacts" }
func (DealStage) TableName() string       { return "deal_stages" }
func (DealStageChange) TableName() string { return "deal_stage_changes" }
func (DealLossReason) TableName() string  { return "deal_loss_reasons" }
func (DealSettings) TableName() string    { return "deal_settings" }
func (CurrencyRate) TableName() string    { return "currency_rates" }
func (DealAnswer) TableName() string      { return "deal_answers" }
