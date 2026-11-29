package accounts

import (
	"time"
)

// AccountDTO represents the B2B client business data for API communication.
type AccountDTO struct {
	ID                 string            `json:"id"`
	CreatedAt          time.Time         `json:"created_at"`
	UpdatedAt          time.Time         `json:"updated_at"`
	Name               string            `json:"name"`
	LegalName          string            `json:"legal_name"`
	RegistrationNumber string            `json:"registration_number"`
	TaxNumber          string            `json:"tax_number"`
	Website            string            `json:"website"`
	Industry           string            `json:"industry"`
	SubSector          string            `json:"sub_sector"`
	EmployeeCount      int               `json:"employee_count"`
	AnnualRevenue      float64           `json:"annual_revenue"`
	LifecycleStage     string            `json:"lifecycle_stage"`
	StrategicTier      string            `json:"strategic_tier"`
	IsStrategicAccount bool              `json:"is_strategic_account"`
	OwnerID            *string           `json:"owner_id,omitempty"`
	OwnerName          string            `json:"owner_name,omitempty"`
	ParentAccountID    *string           `json:"parent_account_id,omitempty"`
	ParentAccountName  string            `json:"parent_account_name,omitempty"`
	Address            string            `json:"address"`
	District           string            `json:"district"`
	Province           string            `json:"province"`
	Country            string            `json:"country"`
	Phone              string            `json:"phone"`
	Email              string            `json:"email"`
	Tags               []string          `json:"tags"`
	Notes              string            `json:"notes"`
	Status             string            `json:"status"`
	Contacts           []ContactDTO      `json:"contacts,omitempty"`
	BusinessUnits      []BusinessUnitDTO `json:"business_units,omitempty"`
	// LinkedExisting is set when a create matched an existing company and was merged into it; NotApplied names the values that were not saved on it.
	LinkedExisting bool     `json:"linked_existing,omitempty"`
	NotApplied     []string `json:"not_applied,omitempty"`
}

// CreateAccountRequest specifies the payload for registering a new B2B Account.
type CreateAccountRequest struct {
	Name               string   `json:"name" binding:"required"`
	LegalName          string   `json:"legal_name"`
	RegistrationNumber string   `json:"registration_number"`
	TaxNumber          string   `json:"tax_number"`
	Website            string   `json:"website"`
	Industry           string   `json:"industry"`
	SubSector          string   `json:"sub_sector"`
	EmployeeCount      int      `json:"employee_count"`
	AnnualRevenue      float64  `json:"annual_revenue"`
	LifecycleStage     string   `json:"lifecycle_stage"` // LEAD | PROSPECT | CUSTOMER | CHURNED
	StrategicTier      string   `json:"strategic_tier"`  // BRONZE | SILVER | GOLD | PLATINUM
	IsStrategicAccount bool     `json:"is_strategic_account"`
	OwnerID            *string  `json:"owner_id"`
	ParentAccountID    *string  `json:"parent_account_id"`
	Address            string   `json:"address"`
	District           string   `json:"district"`
	Province           string   `json:"province"`
	Country            string   `json:"country"`
	Phone              string   `json:"phone"`
	Email              string   `json:"email"`
	Tags               []string `json:"tags"`
	Notes              string   `json:"notes"`
	Status             string   `json:"status"` // ACTIVE | INACTIVE
	// ConfirmCreate saves even when the company looks like an existing one (or reuses an email, phone or domain another has).
	ConfirmCreate bool `json:"confirm_create"`
}

// ContactDTO represents a person associated with a B2B business Account.
type ContactDTO struct {
	ID          string    `json:"id"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
	AccountID   string    `json:"account_id"`
	AccountName string    `json:"account_name,omitempty"`
	FirstName   string    `json:"first_name"`
	LastName    string    `json:"last_name"`
	JobTitle    string    `json:"job_title"`
	Department  string    `json:"department"`
	Email       string    `json:"email"`
	Phone       string    `json:"phone"`
	Mobile      string    `json:"mobile"`
	LinkedInURL string    `json:"linkedin_url"`
	Seniority   string    `json:"seniority"`   // C_LEVEL | VP | DIRECTOR | MANAGER | STAFF
	BuyingRole  string    `json:"buying_role"` // DECISION_MAKER | ECONOMIC_BUYER | CHAMPION | INFLUENCER | GATEKEEPER | USER
	IsPrimary   bool      `json:"is_primary"`
	Notes       string    `json:"notes"`
	Status      string    `json:"status"`
	// LinkedExisting is set when a create matched an existing person and was merged into it; NotApplied names the values that were not saved on it.
	LinkedExisting bool     `json:"linked_existing,omitempty"`
	NotApplied     []string `json:"not_applied,omitempty"`
}

// CreateContactRequest specifies the payload for adding/updating a Contact.
type CreateContactRequest struct {
	FirstName   string `json:"first_name"`
	LastName    string `json:"last_name"`
	JobTitle    string `json:"job_title"`
	Department  string `json:"department"`
	Email       string `json:"email" binding:"required,email"`
	Phone       string `json:"phone"`
	Mobile      string `json:"mobile"`
	LinkedInURL string `json:"linkedin_url"`
	Seniority   string `json:"seniority"`
	BuyingRole  string `json:"buying_role"`
	IsPrimary   bool   `json:"is_primary"`
	Notes       string `json:"notes"`
	Status      string `json:"status"`
	// ConfirmCreate saves even when the person looks like an existing one.
	ConfirmCreate bool `json:"confirm_create"`
}

// BusinessUnitDTO represents an internal segment of a large customer Account.
type BusinessUnitDTO struct {
	ID              string    `json:"id"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
	AccountID       string    `json:"account_id"`
	Name            string    `json:"name"`
	Description     string    `json:"description"`
	Region          string    `json:"region"`
	HeadContactID   *string   `json:"head_contact_id,omitempty"`
	HeadContactName string    `json:"head_contact_name,omitempty"`
}

// CreateBusinessUnitRequest specifies the payload for adding/updating a BusinessUnit.
type CreateBusinessUnitRequest struct {
	Name          string  `json:"name" binding:"required"`
	Description   string  `json:"description"`
	Region        string  `json:"region"`
	HeadContactID *string `json:"head_contact_id"`
}
