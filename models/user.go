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
	Position     string      `json:"position"`

	IsActive    bool       `json:"is_active" gorm:"default:true;index"`
	IsVerified  bool       `json:"is_verified" gorm:"default:false"`
	LastLoginAt *time.Time `json:"last_login_at"`

	// ContactNumber is kept as it is generally useful for university staff.
	ContactNumber string `json:"contact_number" gorm:"index"`

	// ---------------------------------------------------------------
	NRC         string    `json:"nrc"`             
	District    string    `json:"district" gorm:"index"`      
	Province    string    `json:"province"`                   
	Gender      string    `json:"gender" gorm:"index"`        
	DateOfBirth time.Time `json:"date_of_birth" gorm:"index"`

	NRCFront           string `json:"nrc_front"`  
	NRCBack            string `json:"nrc_back"`           
}
