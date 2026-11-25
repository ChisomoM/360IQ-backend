package models

import (
	"github.com/google/uuid"
)

// Account represents a B2B business customer profile.
type Account struct {
	BaseModel
	TenantID string `json:"tenant_id" gorm:"index;not null"`

	Name               string     `json:"name" gorm:"not null"`
	LegalName          string     `json:"legal_name"`
	RegistrationNumber string     `json:"registration_number"`
	TaxNumber          string     `json:"tax_number"`
	Website            string     `json:"website"`
	Industry           string     `json:"industry"` // Sector (Vertical Sales Indexing)
	SubSector          string     `json:"sub_sector"`
	EmployeeCount      int        `json:"employee_count" gorm:"default:0"`
	AnnualRevenue      float64    `json:"annual_revenue" gorm:"type:decimal(15,2);default:0.0"`
	LifecycleStage     string     `json:"lifecycle_stage" gorm:"default:'LEAD'"`  // LEAD | PROSPECT | CUSTOMER | CHURNED
	StrategicTier      string     `json:"strategic_tier" gorm:"default:'BRONZE'"` // BRONZE | SILVER | GOLD | PLATINUM
	IsStrategicAccount bool       `json:"is_strategic_account" gorm:"default:false"`
	OwnerID            *uuid.UUID `json:"owner_id" gorm:"type:uuid"`
	Owner              *User      `json:"owner,omitempty" gorm:"foreignKey:OwnerID;constraint:OnDelete:SET NULL"`
	ParentAccountID    *uuid.UUID `json:"parent_account_id" gorm:"type:uuid"`
	ParentAccount      *Account   `json:"parent_account,omitempty" gorm:"foreignKey:ParentAccountID;constraint:OnDelete:SET NULL"`
	Address            string     `json:"address"`
	District           string     `json:"district"`
	Province           string     `json:"province"`
	Country            string     `json:"country"`
	Phone              string     `json:"phone"`
	Email              string     `json:"email"`
	Tags               string     `json:"tags" gorm:"type:text"` // JSON array string
	Notes              string     `json:"notes" gorm:"type:text"`
	Status             string     `json:"status" gorm:"default:'ACTIVE'"` // ACTIVE | INACTIVE

	// ProfileIQ additions. Aliases and Sites are JSON arrays stored as text.
	Aliases         string     `json:"aliases" gorm:"type:text;default:'[]'"`
	Domain          string     `json:"domain" gorm:"index"` // normalised company domain, never a free-mail domain
	NormalizedName  string     `json:"-" gorm:"index"`
	NormalizedPhone string     `json:"-" gorm:"index"`
	SizeBand        string     `json:"size_band"`
	Sites           string     `json:"sites" gorm:"type:text;default:'[]'"`
	BackgroundNotes string     `json:"background_notes" gorm:"type:text"`
	ReputationNotes string     `json:"reputation_notes" gorm:"type:text"`
	MergedIntoID    *uuid.UUID `json:"merged_into_id,omitempty" gorm:"type:uuid;index"`

	// People are not deleted with the company: the FK nulls the primary pointer
	// and the person-company link rows keep the history.
	Contacts      []Contact      `json:"contacts,omitempty" gorm:"foreignKey:AccountID;constraint:OnDelete:SET NULL"`
	BusinessUnits []BusinessUnit `json:"business_units,omitempty" gorm:"foreignKey:AccountID;constraint:OnDelete:CASCADE"`
}
