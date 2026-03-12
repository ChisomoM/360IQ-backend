package models

import (
	"time"

	"github.com/google/uuid"
)

// PaymentMethod represents how the payment was made
type PaymentMethod string

const (
	PaymentMethodBankTransfer PaymentMethod = "bank_transfer"
	PaymentMethodOnline       PaymentMethod = "online"
	PaymentMethodCash         PaymentMethod = "cash"
	PaymentMethodMobileMoney  PaymentMethod = "mobile_money"
)

// PaymentType categorizes the payment purpose
type PaymentType string

const (
	PaymentTypeApplicationFee   PaymentType = "application_fee"
	PaymentTypeTuitionFee       PaymentType = "tuition_fee"
	PaymentTypeRegistrationFee  PaymentType = "registration_fee"
	PaymentTypeAccommodationFee PaymentType = "accommodation_fee"
	PaymentTypeCustom           PaymentType = "custom"
)

// PaymentStatus tracks payment processing
type PaymentStatus string

const (
	PaymentStatusPending  PaymentStatus = "pending"
	PaymentStatusVerified PaymentStatus = "verified"
	PaymentStatusRejected PaymentStatus = "rejected"
)

// Payment represents a financial transaction
type Payment struct {
	BaseModel

	// Link to Student (or Applicant via UserID)
	StudentID *uuid.UUID `json:"student_id" gorm:"type:uuid;index"`
	Student   *Student   `json:"student,omitempty" gorm:"foreignKey:StudentID"`

	UserID uuid.UUID `json:"user_id" gorm:"type:uuid;index;not null"`
	User   User      `json:"user" gorm:"foreignKey:UserID"`

	// Payment Details
	Amount        float64       `json:"amount" gorm:"not null"`
	Currency      string        `json:"currency" gorm:"default:'ZMW'"` // ZMW, USD
	PaymentDate   time.Time     `json:"payment_date" gorm:"not null"`
	PaymentMethod PaymentMethod `json:"payment_method" gorm:"not null"`
	PaymentType   PaymentType   `json:"payment_type" gorm:"not null"`
	PaymentRef    string        `json:"payment_ref" gorm:"index"` // Transaction ID / Receipt No

	// Proof of Payment (Document)
	ProofDocumentID *uuid.UUID `json:"proof_document_id" gorm:"type:uuid"`
	ProofDocument   *Document  `json:"proof_document,omitempty" gorm:"foreignKey:ProofDocumentID"`

	// Status & Verification
	Status          PaymentStatus `json:"status" gorm:"default:'pending';index"`
	VerifiedByID    *uuid.UUID    `json:"verified_by_id" gorm:"type:uuid"`
	VerifiedBy      *User         `json:"verified_by,omitempty" gorm:"foreignKey:VerifiedByID"`
	VerifiedAt      *time.Time    `json:"verified_at"`
	RejectionReason string        `json:"rejection_reason"`

	Notes string `json:"notes"`
}

func (Payment) TableName() string {
	return "payments"
}
