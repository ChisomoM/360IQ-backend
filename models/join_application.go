package models

import (
	"time"
)

// JoinApplication represents a membership registration form before approval
type JoinApplication struct {
	BaseModel
	Email        string `json:"email" gorm:"uniqueIndex;not null"`
	PasswordHash string `json:"-" gorm:"not null"`
	FirstName    string `json:"first_name"`
	LastName     string `json:"last_name"`

	// Personal Details
	NRC           string `json:"nrc" gorm:"index"` // NRC might be duplicated in rejected apps
	ContactNumber string `json:"contact_number" gorm:"index"`

	// School Information
	School      string    `json:"school"`
	District    string    `json:"district" gorm:"index"`
	Province    string    `json:"province"`
	POBox       string    `json:"po_box"`
	Gender      string    `json:"gender" gorm:"index"`
	DateOfBirth time.Time `json:"date_of_birth" gorm:"index"`

	// Employment Details
	TSManNo          string `json:"ts_man_no" gorm:"index"`
	EmploymentNo     string `json:"employment_no"`
	SalaryScale      string `json:"salary_scale"`
	PreviousUnion    string `json:"previous_union"`
	PayPoint         string `json:"pay_point"`
	PayPointDistrict string `json:"pay_point_district"`

	// Application Details
	ApplicationDate  time.Time `json:"application_date"`
	ReasonForJoining string    `json:"reason_for_joining"`
	ReferralCode     string    `json:"referral_code"`

	// Documents (MinIO URLs)
	NRCFront           string `json:"nrc_front"`
	NRCBack            string `json:"nrc_back"`
	ApplicantSignature string `json:"applicant_signature"`
	Bucket             string `json:"bucket"` // MinIO bucket name for this tenant

	// Status Management
	Status string `json:"status" gorm:"default:'pending';index"` // pending, approved, rejected
}
