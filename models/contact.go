package models

import (
	"github.com/google/uuid"
)

// Contact represents an individual associated with an Account.
type Contact struct {
	BaseModel
	TenantID string `json:"tenant_id" gorm:"index;not null"`

	AccountID   uuid.UUID `json:"account_id" gorm:"type:uuid;index;not null"`
	Account     *Account  `json:"account,omitempty" gorm:"foreignKey:AccountID;constraint:OnDelete:CASCADE"`
	FirstName   string    `json:"first_name"`
	LastName    string    `json:"last_name"`
	JobTitle    string    `json:"job_title"`
	Department  string    `json:"department"` // department or function
	Email       string    `json:"email"`
	Phone       string    `json:"phone"`
	Mobile      string    `json:"mobile"`
	LinkedInURL string    `json:"linkedin_url"`
	Seniority   string    `json:"seniority" gorm:"default:'STAFF'"` // C_LEVEL | VP | DIRECTOR | MANAGER | STAFF
	BuyingRole  string    `json:"buying_role" gorm:"default:'USER'"` // DECISION_MAKER | ECONOMIC_BUYER | CHAMPION | INFLUENCER | GATEKEEPER | USER
	IsPrimary   bool      `json:"is_primary" gorm:"default:false"`
	Notes       string    `json:"notes" gorm:"type:text"`
	Status      string    `json:"status" gorm:"default:'ACTIVE'"` // ACTIVE | INACTIVE
}
