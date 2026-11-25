package models

import (
	"github.com/google/uuid"
)

// Contact represents an individual associated with an Account.
type Contact struct {
	BaseModel
	TenantID string `json:"tenant_id" gorm:"index;not null"`

	// AccountID is the current primary company, kept for compatibility. A person
	// may have many companies through PersonCompanyLink, so it is nullable.
	AccountID   *uuid.UUID `json:"account_id" gorm:"type:uuid;index"`
	Account     *Account   `json:"account,omitempty" gorm:"foreignKey:AccountID;constraint:OnDelete:SET NULL"`
	FirstName   string     `json:"first_name"`
	LastName    string     `json:"last_name"`
	JobTitle    string     `json:"job_title"`
	Department  string     `json:"department"` // department or function
	Email       string     `json:"email"`
	Phone       string     `json:"phone"`
	Mobile      string     `json:"mobile"`
	LinkedInURL string     `json:"linkedin_url"`
	Seniority   string     `json:"seniority" gorm:"default:'STAFF'"`  // C_LEVEL | VP | DIRECTOR | MANAGER | STAFF
	BuyingRole  string     `json:"buying_role" gorm:"default:'USER'"` // DECISION_MAKER | ECONOMIC_BUYER | CHAMPION | INFLUENCER | GATEKEEPER | USER
	IsPrimary   bool       `json:"is_primary" gorm:"default:false"`
	Notes       string     `json:"notes" gorm:"type:text"`
	Status      string     `json:"status" gorm:"default:'ACTIVE'"` // ACTIVE | INACTIVE

	// ProfileIQ additions.
	NormalizedEmail  string     `json:"-" gorm:"index"`
	NormalizedPhone  string     `json:"-" gorm:"index"`
	NormalizedMobile string     `json:"-" gorm:"index"`
	NormalizedName   string     `json:"-" gorm:"index"`
	PreferredChannel string     `json:"preferred_channel"`                       // EMAIL | PHONE | WHATSAPP | SMS | IN_PERSON
	ConsentStatus    string     `json:"consent_status" gorm:"default:'UNKNOWN'"` // UNKNOWN | GRANTED | DECLINED | WITHDRAWN
	Interests        string     `json:"interests" gorm:"type:text;default:'[]'"` // JSON array
	StatedNeeds      string     `json:"stated_needs" gorm:"type:text"`
	Commitments      string     `json:"commitments" gorm:"type:text"`
	MergedIntoID     *uuid.UUID `json:"merged_into_id,omitempty" gorm:"type:uuid;index"`
}
