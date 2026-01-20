package models

import (
	"time"

	"github.com/google/uuid"
)

// PaymentMethod represents how the payment was made
type PaymentMethod string

const (
	PaymentMethodSalaryDeduction PaymentMethod = "salary_deduction"
	PaymentMethodManual          PaymentMethod = "manual"
	PaymentMethodBankTransfer    PaymentMethod = "bank_transfer"
	PaymentMethodCash            PaymentMethod = "cash"
)

// Payment represents a financial transaction (e.g., member subscription)
type Payment struct {
	BaseModel
	MemberID      uuid.UUID     `json:"member_id" gorm:"type:uuid;index;not null"`
	Member        User          `json:"member" gorm:"foreignKey:MemberID"`
	MemberName    string        `json:"member_name"`
	Amount        float64       `json:"amount" gorm:"not null"`
	PaymentDate   time.Time     `json:"payment_date" gorm:"not null"`
	PaymentMethod PaymentMethod `json:"payment_method" gorm:"not null"`
	Notes         string        `json:"notes"`
	RecordedByID  uuid.UUID     `json:"recorded_by_id" gorm:"type:uuid;index"`
	RecordedBy    User          `json:"recorded_by" gorm:"foreignKey:RecordedByID"`
}
