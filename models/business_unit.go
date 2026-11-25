package models

import (
	"github.com/google/uuid"
)

// BusinessUnit represents an internal division or division segment of a large customer Account.
type BusinessUnit struct {
	BaseModel
	TenantID string `json:"tenant_id" gorm:"index;not null"`

	AccountID     uuid.UUID  `json:"account_id" gorm:"type:uuid;index;not null"`
	Account       *Account   `json:"account,omitempty" gorm:"foreignKey:AccountID;constraint:OnDelete:CASCADE"`
	Name          string     `json:"name" gorm:"not null"`
	Description   string     `json:"description" gorm:"type:text"`
	Region        string     `json:"region"`
	HeadContactID *uuid.UUID `json:"head_contact_id" gorm:"type:uuid"`
	HeadContact   *Contact   `json:"head_contact,omitempty" gorm:"foreignKey:HeadContactID;constraint:OnDelete:SET NULL"`
}
