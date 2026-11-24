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
	LifecycleStage     string     `json:"lifecycle_stage" gorm:"default:'LEAD'"` // LEAD | PROSPECT | CUSTOMER | CHURNED
	StrategicTier      string     `json:"strategic_tier" gorm:"default:'BRONZE'"`  // BRONZE | SILVER | GOLD | PLATINUM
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

	Contacts      []Contact      `json:"contacts,omitempty" gorm:"foreignKey:AccountID;constraint:OnDelete:CASCADE"`
	BusinessUnits []BusinessUnit `json:"business_units,omitempty" gorm:"foreignKey:AccountID;constraint:OnDelete:CASCADE"`
}
