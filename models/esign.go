package models

import (
	"time"

	"github.com/google/uuid"
)

// External signing (modules/esign). An envelope is one send of one document to
// a list of recipients; it carries its own audit trail in esign_events.

// ESignEnvelope is one send of a document for signature.
type ESignEnvelope struct {
	TenantBaseModel
	DocumentID uuid.UUID  `json:"document_id" gorm:"type:uuid;not null;index"`
	ContractID *uuid.UUID `json:"contract_id" gorm:"type:uuid;index"` // set when sent from a ContractIQ contract
	SenderID   uuid.UUID  `json:"sender_id" gorm:"type:uuid;not null;index"`
	SenderName string     `json:"sender_name"`
	Title      string     `json:"title"`
	Message    string     `json:"message" gorm:"type:text"`

	Status       string `json:"status" gorm:"not null;index"`  // DRAFT | SENT | VIEWED | PARTIALLY_SIGNED | COMPLETED | DECLINED | EXPIRED | CANCELLED
	SigningOrder string `json:"signing_order" gorm:"not null"` // PARALLEL | SEQUENTIAL
	VerifyMethod string `json:"verify_method" gorm:"not null"` // EMAIL_CODE | LINK | ACCESS_CODE
	ExpiryDays   int    `json:"expiry_days" gorm:"not null;default:14"`
	WarnDays     int    `json:"warn_days" gorm:"not null;default:2"`    // expiry warning, days before
	RemindEvery  int    `json:"remind_every" gorm:"not null;default:3"` // days between automatic reminders; 0 = off

	// The file that was sent, pinned at send time, and the sealed result.
	OriginalVersionID *uuid.UUID `json:"original_version_id" gorm:"type:uuid"` // the document_versions row, when the version has one
	OriginalVersion   int        `json:"original_version"`
	OriginalPath      string     `json:"-"`
	OriginalHash      string     `json:"original_hash"`
	OriginalPages     int        `json:"original_pages"`
	FinalVersion      int        `json:"final_version"`
	FinalPath         string     `json:"-"`
	FinalHash         string     `json:"final_hash"`
	Seal              string     `json:"seal"`        // HMAC-SHA256 of the envelope id and final hash
	SealKeyID         string     `json:"seal_key_id"` // which configured key made the seal
	SealError         string     `json:"-"`
	SealAttempts      int        `json:"-" gorm:"not null;default:0"`

	SentAt         *time.Time `json:"sent_at"`
	ExpiresAt      *time.Time `json:"expires_at" gorm:"index"`
	WarnedAt       *time.Time `json:"warned_at"`
	CompletedAt    *time.Time `json:"completed_at"` // set with the last signature; completion then runs once
	SealedAt       *time.Time `json:"sealed_at"`
	ContractDoneAt *time.Time `json:"-"` // the signing was recorded on the contract
	CopiesSentAt   *time.Time `json:"-"` // the sealed copies were emailed
	DeclinedAt     *time.Time `json:"declined_at"`
	CancelledAt    *time.Time `json:"cancelled_at"`
	CancelReason   string     `json:"cancel_reason"`
	ExpiredAt      *time.Time `json:"expired_at"`
	PurgeAfter     *time.Time `json:"purge_after" gorm:"index"` // personal data of recipients is reduced after this date
	PurgedAt       *time.Time `json:"purged_at"`
}

// ESignRecipient is one person on an envelope.
type ESignRecipient struct {
	TenantBaseModel
	EnvelopeID uuid.UUID  `json:"envelope_id" gorm:"type:uuid;not null;index"`
	Name       string     `json:"name"`
	Email      string     `json:"email" gorm:"index"`
	Role       string     `json:"role" gorm:"not null"` // SIGNER | APPROVER | VIEWER | CC
	Order      int        `json:"order" gorm:"column:routing_order;not null;default:1"`
	UserID     *uuid.UUID `json:"user_id" gorm:"type:uuid"`    // picked from users
	ContactID  *uuid.UUID `json:"contact_id" gorm:"type:uuid"` // picked from ProfileIQ
	// ContractSignerID links the recipient to the contract signer it stands for.
	ContractSignerID *uuid.UUID `json:"contract_signer_id" gorm:"type:uuid"`

	Status string `json:"status" gorm:"not null;index"` // WAITING | SENT | EMAIL_FAILED | VIEWED | SIGNED | APPROVED | DECLINED | REJECTED | COPIED

	TokenHash      string     `json:"-" gorm:"index"`
	TokenVersion   int        `json:"-" gorm:"not null;default:0"`
	TokenIssuedAt  *time.Time `json:"-"`
	AccessCodeHash string     `json:"-"`

	CodeHash      string     `json:"-"`
	CodeExpiresAt *time.Time `json:"-"`
	CodeTries     int        `json:"-" gorm:"not null;default:0"` // wrong tries on the current code
	CodeFailures  int        `json:"-" gorm:"not null;default:0"` // wrong tries since the last success or lockout
	CodesSent     int        `json:"-" gorm:"not null;default:0"` // codes sent in the current window
	CodeWindowAt  *time.Time `json:"-"`
	LockedUntil   *time.Time `json:"locked_until"`

	SessionHash      string     `json:"-"`
	SessionExpiresAt *time.Time `json:"-"`
	VerifiedAt       *time.Time `json:"verified_at"`
	VerifiedBy       string     `json:"verified_by"` // the method used: EMAIL_CODE | LINK | ACCESS_CODE

	NotifiedAt     *time.Time `json:"notified_at"`
	ViewedAt       *time.Time `json:"viewed_at"`
	CompletedAt    *time.Time `json:"completed_at"` // signed, approved, declined or rejected
	DeclineReason  string     `json:"decline_reason" gorm:"type:text"`
	LastRemindedAt *time.Time `json:"last_reminded_at"`
	Reminders      int        `json:"reminders" gorm:"not null;default:0"`

	SignatureMethod string `json:"signature_method"`   // DRAW | TYPE | UPLOAD
	SignatureImage  string `json:"-" gorm:"type:text"` // PNG data URL
	InitialsImage   string `json:"-" gorm:"type:text"` // PNG data URL
	SignIP          string `json:"-"`
	SignDevice      string `json:"-"`
}

// ESignField is a place on a page that a recipient fills.
type ESignField struct {
	TenantBaseModel
	EnvelopeID  uuid.UUID  `json:"envelope_id" gorm:"type:uuid;not null;index"`
	RecipientID uuid.UUID  `json:"recipient_id" gorm:"type:uuid;not null;index"`
	Type        string     `json:"type" gorm:"not null"` // SIGNATURE | INITIALS | DATE | NAME | TEXT
	Page        int        `json:"page" gorm:"not null"`
	X           float64    `json:"x"` // 0-1 from the left
	Y           float64    `json:"y"` // 0-1 from the top
	W           float64    `json:"w"`
	H           float64    `json:"h"`
	Required    bool       `json:"required" gorm:"not null;default:true"`
	Label       string     `json:"label"`
	Value       string     `json:"value" gorm:"type:text"` // text, name and date fields; signatures use the recipient's image
	FilledAt    *time.Time `json:"filled_at"`
}

// ESignEvent is one entry in an envelope's audit trail. Rows are chained:
// Hash = SHA-256(PrevHash | the row's content | PersonalHash), so a removed or
// edited row shows. PersonalHash covers the personal fields (actor name and
// email, IP, device, details): the retention purge replaces those fields with
// a marker and keeps both hashes, so the chain still verifies after it.
type ESignEvent struct {
	ID           uuid.UUID  `json:"id" gorm:"type:uuid;primaryKey"`
	TenantID     string     `json:"tenant_id" gorm:"not null;index"`
	EnvelopeID   uuid.UUID  `json:"envelope_id" gorm:"type:uuid;not null;index"`
	RecipientID  *uuid.UUID `json:"recipient_id" gorm:"type:uuid"`
	Seq          int        `json:"seq" gorm:"not null"`
	Event        string     `json:"event" gorm:"not null"`
	ActorKind    string     `json:"actor_kind"` // SENDER | RECIPIENT | SYSTEM
	ActorUserID  *uuid.UUID `json:"actor_user_id" gorm:"type:uuid"`
	ActorName    string     `json:"actor_name"`
	ActorEmail   string     `json:"actor_email"`
	IP           string     `json:"ip"`
	Device       string     `json:"device"`
	VerifyMethod string     `json:"verify_method"`
	DocumentHash string     `json:"document_hash"`
	Details      string     `json:"details" gorm:"type:text"` // JSON
	PersonalHash string     `json:"personal_hash"`
	Purged       bool       `json:"purged" gorm:"not null;default:false"`
	PrevHash     string     `json:"prev_hash"`
	Hash         string     `json:"hash"`
	CreatedAt    time.Time  `json:"created_at"`
}

// ESignNotification is an in-app message to the sender about their envelope.
type ESignNotification struct {
	TenantBaseModel
	UserID     uuid.UUID  `json:"user_id" gorm:"type:uuid;not null;index"`
	EnvelopeID uuid.UUID  `json:"envelope_id" gorm:"type:uuid;not null;index"`
	DocumentID uuid.UUID  `json:"document_id" gorm:"type:uuid"`
	Kind       string     `json:"kind"`
	Text       string     `json:"text"`
	ReadAt     *time.Time `json:"read_at"`
}

func (ESignEnvelope) TableName() string     { return "esign_envelopes" }
func (ESignRecipient) TableName() string    { return "esign_recipients" }
func (ESignField) TableName() string        { return "esign_fields" }
func (ESignEvent) TableName() string        { return "esign_events" }
func (ESignNotification) TableName() string { return "esign_notifications" }
