package models

import (
	"time"

	"github.com/google/uuid"
)

// Role represents a user role with a specific scope level
type Role struct {
	BaseModel
	Name        string       `json:"name" gorm:"uniqueIndex;not null"`
	Description string       `json:"description"`
	Level       string       `json:"level" gorm:"default:'global'"` // global, provincial, district
	IsDefault   bool         `json:"is_default" gorm:"default:false"`
	Permissions []Permission `json:"permissions" gorm:"many2many:role_permissions;"`
}

// Permission represents a granular permission with a category
type Permission struct {
	BaseModel
	Code         string `json:"code" gorm:"uniqueIndex;not null"` // e.g., "users:read"
	Description  string `json:"description"`
	Category     string `json:"category" gorm:"index"` // e.g., "MEMBERS", "FINANCE", "SYSTEM"
	IsGlobalOnly bool   `json:"is_global_only" gorm:"default:false"`
}

// AccountType defines the type of user account
type AccountType string

const (
	AccountTypeStaff   AccountType = "staff"
	AccountTypeStudent AccountType = "student"
	AccountTypeAdmin   AccountType = "admin"
)

// User represents a user in a tenant database
type User struct {
	BaseModel
	Email        string      `json:"email" gorm:"uniqueIndex;not null"`
	PasswordHash string      `json:"-" gorm:"not null"`
	AccountType  AccountType `json:"account_type" gorm:"default:'staff';index"` // staff, student, admin
	FirstName    string      `json:"first_name"`
	LastName     string      `json:"last_name"`

	// Role Relationship through Foreign Key
	RoleID uuid.UUID `json:"role_id" gorm:"type:uuid;index"`
	Role   Role      `json:"role" gorm:"foreignKey:RoleID"`

	// University-specific Fields (UNIDIMS)
	StaffNumber  string      `json:"staff_number" gorm:"index"`            // University staff ID
	DepartmentID *uuid.UUID  `json:"department_id" gorm:"type:uuid;index"` // Foreign key to Department
	Department   *Department `json:"department,omitempty" gorm:"foreignKey:DepartmentID;constraint:OnDelete:SET NULL"`
	Position     string      `json:"position"` // e.g., "Registrar", "HR Officer", "Dean", "Lecturer"

	IsActive    bool       `json:"is_active" gorm:"default:true;index"`
	IsVerified  bool       `json:"is_verified" gorm:"default:false"`
	LastLoginAt *time.Time `json:"last_login_at"`

	// ContactNumber is kept as it is generally useful for university staff.
	ContactNumber string `json:"contact_number" gorm:"index"`

	// ---------------------------------------------------------------
	// DEPRECATED — Legacy fields from the UnionNexus teacher-union
	// system. These are no longer used in UNIDIMS and should be
	// removed in a future migration once confirmed safe to drop.
	// ---------------------------------------------------------------

	// Union regional-governance fields
	AssignedRegions string `json:"assigned_regions" gorm:"type:jsonb"`  // Deprecated: replaced by DepartmentID
	MyReferralCode  string `json:"my_referral_code" gorm:"uniqueIndex"` // Deprecated: referral system removed

	// Union member identity / demographics
	NRC         string    `json:"nrc" gorm:"uniqueIndex"`     // Deprecated: NRC not relevant for university staff DMS
	School      string    `json:"school"`                     // Deprecated: teacher's school assignment
	District    string    `json:"district" gorm:"index"`      // Deprecated: union regional hierarchy
	Province    string    `json:"province"`                   // Deprecated: union regional hierarchy
	POBox       string    `json:"po_box"`                     // Deprecated: union postal field
	Gender      string    `json:"gender" gorm:"index"`        // Deprecated: union member demographics
	DateOfBirth time.Time `json:"date_of_birth" gorm:"index"` // Deprecated: union member demographics

	// Union employment details
	TSManNo          string `json:"ts_man_no" gorm:"index"` // Deprecated: Teacher Service Management Number
	EmploymentNo     string `json:"employment_no"`          // Deprecated: union employment number
	SalaryScale      string `json:"salary_scale"`           // Deprecated: teacher salary scale
	PayPoint         string `json:"pay_point"`              // Deprecated: teacher pay point
	PayPointDistrict string `json:"pay_point_district"`     // Deprecated: teacher pay point district

	// Union join-application fields
	ApplicationDate  time.Time `json:"application_date"`   // Deprecated: union membership application date
	ReasonForJoining string    `json:"reason_for_joining"` // Deprecated: union join reason

	// Union document uploads (NRC scans, signature)
	NRCFront           string `json:"nrc_front"`           // Deprecated: NRC document scan
	NRCBack            string `json:"nrc_back"`            // Deprecated: NRC document scan
	ApplicantSignature string `json:"applicant_signature"` // Deprecated: union join form signature
}
