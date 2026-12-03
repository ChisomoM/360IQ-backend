package models

import (
	"time"

	"github.com/google/uuid"
)

// ApplicationStatus represents the review lifecycle of a staff application
type ApplicationStatus string

const (
	ApplicationStatusPending  ApplicationStatus = "pending"
	ApplicationStatusApproved ApplicationStatus = "approved"
	ApplicationStatusRejected ApplicationStatus = "rejected"
)

// StaffApplication is submitted by prospective staff members via the public
// self-onboarding portal. On approval an HR officer sets a temp password and
// the system creates a User + StaffProfile atomically.
type StaffApplication struct {
	BaseModel

	// TenantID is the organisation applied to. It is set by the server and is
	// not part of the API body (json:"-").
	TenantID string `json:"-" gorm:"index"`

	// Applicant identity
	FirstName     string     `json:"first_name" gorm:"not null"`
	LastName      string     `json:"last_name" gorm:"not null"`
	Email         string     `json:"email" gorm:"uniqueIndex;not null"`
	NationalID    string     `json:"national_id" gorm:"index"`
	ContactNumber string     `json:"contact_number"`
	Gender        string     `json:"gender"`
	DateOfBirth   *time.Time `json:"date_of_birth"`

	// Employment intent
	DepartmentID     *uuid.UUID     `json:"department_id" gorm:"type:uuid;index"`
	Department       *Department    `json:"department,omitempty" gorm:"foreignKey:DepartmentID;constraint:OnDelete:SET NULL"`
	Position         string         `json:"position"`
	EmploymentType   EmploymentType `json:"employment_type" gorm:"type:varchar(20)"`
	EmploymentNumber string         `json:"employment_number" gorm:"index"`
	SalaryScale      string         `json:"salary_scale"`

	// Supporting information
	// Qualifications stored as JSONB array: [{degree, institution, year}]
	Qualifications   string `json:"qualifications" gorm:"type:jsonb;default:'[]'"`
	// SupportingDocs stored as JSONB array of document references
	SupportingDocs   string `json:"supporting_docs" gorm:"type:jsonb;default:'[]'"`
	ReasonForJoining string `json:"reason_for_joining" gorm:"type:text"`

	// Review lifecycle
	Status        ApplicationStatus `json:"status" gorm:"type:varchar(20);default:'pending';index"`
	ReviewedByID  *uuid.UUID        `json:"reviewed_by_id" gorm:"type:uuid"`
	ReviewedBy    *User             `json:"reviewed_by,omitempty" gorm:"foreignKey:ReviewedByID;constraint:OnDelete:SET NULL"`
	ReviewedAt    *time.Time        `json:"reviewed_at"`
	ReviewerNotes string            `json:"reviewer_notes" gorm:"type:text"`

	// TempPassword is set by HR on approval and returned ONCE in the API response.
	// It is NOT stored in this table — the hash lives in users.password_hash.
	// This field uses gorm:"-" so GORM never reads/writes it.
	TempPassword string `json:"temp_password,omitempty" gorm:"-"`
}

// TableName specifies the table name for StaffApplication
func (StaffApplication) TableName() string {
	return "staff_applications"
}
