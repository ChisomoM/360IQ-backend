package models

import (
	"time"

	"github.com/google/uuid"
)

// Application represents a student admission application
type Application struct {
	BaseModel

	// Link to User account (created upon submission)
	UserID uuid.UUID `json:"user_id" gorm:"type:uuid;index"`
	User   User      `json:"user" gorm:"foreignKey:UserID"`

	// Department (Programme/School)
	DepartmentID *uuid.UUID  `json:"department_id" gorm:"type:uuid;index"`
	Department   *Department `json:"department,omitempty" gorm:"foreignKey:DepartmentID"`

	// Personal Details
	FirstName          string    `json:"first_name" gorm:"not null"`
	LastName           string    `json:"last_name" gorm:"not null"`
	Email              string    `json:"email" gorm:"index;not null"`
	PhoneNumber        string    `json:"phone_number"`
	DateOfBirth        time.Time `json:"date_of_birth"`
	Gender             string    `json:"gender"`
	MaritalStatus      string    `json:"marital_status"`
	Nationality        string    `json:"nationality"`
	NRC                string    `json:"nrc" gorm:"index"` // NRC or Passport
	PassportNumber     string    `json:"passport_number"`
	ResidentialAddress string    `json:"residential_address" gorm:"type:text"`

	// Next of Kin
	NextOfKinName         string `json:"next_of_kin_name"`
	NextOfKinRelationship string `json:"next_of_kin_relationship"`
	NextOfKinContact      string `json:"next_of_kin_contact"`

	// Academic Information
	ModeOfStudy      string `json:"mode_of_study"`      // Full-time, Part-time, Distance
	ProgrammeOfStudy string `json:"programme_of_study"` // e.g., BSc Computer Science
	YearOfStudy      int    `json:"year_of_study"`      // 1, 2, 3...
	Intake           string `json:"intake"`             // e.g., Jan 2026

	// Previous Education (optional, can be documents)
	PreviousSchool string `json:"previous_school"`

	// Status Management
	Status          string     `json:"status" gorm:"default:'pending';index"` // pending, under_review, approved, rejected, enrolled
	ApplicationDate time.Time  `json:"application_date" gorm:"autoCreateTime"`
	ReviewedBy      *uuid.UUID `json:"reviewed_by" gorm:"type:uuid"`
	ReviewedAt      *time.Time `json:"reviewed_at"`
	ReviewComments  string     `json:"review_comments" gorm:"type:text"`

	// Payment
	ApplicationFeePaid bool   `json:"application_fee_paid" gorm:"default:false"`
	PaymentReference   string `json:"payment_reference"` // Reference to Payment record

	// Documents (We can link effectively via DMS using OwnerID=UserID or Category)
	// But keeping direct references for key docs might be useful or just rely on DMS
}

func (Application) TableName() string {
	return "applications"
}
