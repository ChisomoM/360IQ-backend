package models

import (
	"time"

	"github.com/google/uuid"
)

// EmploymentType defines how a staff member is engaged
type EmploymentType string

const (
	EmploymentTypePermanent  EmploymentType = "permanent"
	EmploymentTypeContract   EmploymentType = "contract"
	EmploymentTypePartTime   EmploymentType = "part_time"
	EmploymentTypeProbation  EmploymentType = "probation"
)

// LeaveType categorises the nature of a leave request
type LeaveType string

const (
	LeaveTypeAnnual       LeaveType = "annual"
	LeaveTypeSick         LeaveType = "sick"
	LeaveTypeMaternity    LeaveType = "maternity"
	LeaveTypePaternity    LeaveType = "paternity"
	LeaveTypeCompassionate LeaveType = "compassionate"
	LeaveTypeUnpaid       LeaveType = "unpaid"
)

// LeaveStatus tracks the lifecycle of a leave request
type LeaveStatus string

const (
	LeaveStatusPending   LeaveStatus = "pending"
	LeaveStatusApproved  LeaveStatus = "approved"
	LeaveStatusRejected  LeaveStatus = "rejected"
	LeaveStatusCancelled LeaveStatus = "cancelled"
)

// ProfileStatus represents whether the staff profile has a linked system account
type ProfileStatus string

const (
	ProfileStatusActive         ProfileStatus = "active"
	ProfileStatusInactive       ProfileStatus = "inactive"
	ProfileStatusPendingAccount ProfileStatus = "pending_account"
)

// StaffProfile holds extended HR employment data for a user.
// Kept separate from User (auth entity) to avoid polluting auth with HR concerns.
// UserID is nullable — profiles created without a system account have UserID = nil
// and rely on FullName/Email/ContactNumber for identity.
type StaffProfile struct {
	BaseModel
	TenantID     string    `json:"tenant_id" gorm:"uniqueIndex:idx_staff_profiles_tenant_user;uniqueIndex:idx_staff_profiles_tenant_email;uniqueIndex:idx_staff_profiles_tenant_national_id;uniqueIndex:idx_staff_profiles_tenant_employment_number;index;not null"`

	// Optional 1:1 link to the auth user record (nil = offline/no-account profile)
	UserID *uuid.UUID `json:"user_id" gorm:"type:uuid;uniqueIndex:idx_staff_profiles_tenant_user"`
	User   *User      `json:"user,omitempty" gorm:"foreignKey:UserID"`

	// Offline identity fields — populated when UserID is nil, or cached from User
	FullName      string        `json:"full_name"`
	Email         string        `json:"email" gorm:"uniqueIndex:idx_staff_profiles_tenant_email;index"`
	ContactNumber string        `json:"contact_number"`
	Position      string        `json:"position"`
	ProfileStatus ProfileStatus `json:"profile_status" gorm:"type:varchar(30);default:'active';index"`

	// Identity
	NationalID  string     `json:"national_id" gorm:"uniqueIndex:idx_staff_profiles_tenant_national_id;index"`
	Gender      string     `json:"gender"`
	DateOfBirth *time.Time `json:"date_of_birth"`

	// Employment details
	EmploymentType    EmploymentType `json:"employment_type" gorm:"type:varchar(20);index"`
	EmploymentNumber  string         `json:"employment_number" gorm:"uniqueIndex:idx_staff_profiles_tenant_employment_number;index"`
	ContractStartDate *time.Time     `json:"contract_start_date"`
	ContractEndDate   *time.Time     `json:"contract_end_date"` // nil = open-ended permanent
	SalaryScale       string         `json:"salary_scale"`

	// Qualifications stored as JSONB array: [{degree, institution, year}]
	Qualifications string `json:"qualifications" gorm:"type:jsonb;default:'[]'"`

	// Emergency contact stored as JSONB object: {name, phone, relation}
	EmergencyContact string `json:"emergency_contact" gorm:"type:jsonb;default:'{}'"`

	// Onboarding tracking
	IsOnboarded bool       `json:"is_onboarded" gorm:"default:false"`
	OnboardedAt *time.Time `json:"onboarded_at"`
}

// TableName specifies the table name for StaffProfile
func (StaffProfile) TableName() string {
	return "staff_profiles"
}

// LeaveRequest represents a staff member's leave request and its approval lifecycle
type LeaveRequest struct {
	TenantBaseModel

	// The staff member requesting leave
	StaffID uuid.UUID `json:"staff_id" gorm:"type:uuid;index;not null"`
	Staff   User      `json:"staff" gorm:"foreignKey:StaffID"`

	// Leave details
	LeaveType LeaveType `json:"leave_type" gorm:"type:varchar(20);index;not null"`
	StartDate time.Time `json:"start_date" gorm:"not null"`
	EndDate   time.Time `json:"end_date" gorm:"not null"`
	TotalDays int       `json:"total_days" gorm:"not null"`
	Reason    string    `json:"reason" gorm:"type:text"`

	// Optional supporting document (e.g. sick note, uploaded via the document system)
	SupportingDocID *uuid.UUID `json:"supporting_doc_id" gorm:"type:uuid"`
	SupportingDoc   *Document  `json:"supporting_doc,omitempty" gorm:"foreignKey:SupportingDocID"`

	// Approval outcome
	Status           LeaveStatus `json:"status" gorm:"type:varchar(20);default:'pending';index"`
	ApprovedByID     *uuid.UUID  `json:"approved_by_id" gorm:"type:uuid"`
	ApprovedBy       *User       `json:"approved_by,omitempty" gorm:"foreignKey:ApprovedByID"`
	ApprovedAt       *time.Time  `json:"approved_at"`
	ApproverComments string      `json:"approver_comments" gorm:"type:text"`
}

// TableName specifies the table name for LeaveRequest
func (LeaveRequest) TableName() string {
	return "leave_requests"
}

// HRAnalytics is a computed response struct (not a DB model)
type HRAnalytics struct {
	TotalStaff             int64                    `json:"total_staff"`
	ActiveStaff            int64                    `json:"active_staff"`
	StaffByDepartment      []DeptHeadcount          `json:"staff_by_department"`
	StaffByEmploymentType  []EmploymentTypeSplit     `json:"staff_by_employment_type"`
	LeaveByStatus          []LeaveStatusCount        `json:"leave_by_status"`
	LeaveByType            []LeaveTypeCount          `json:"leave_by_type"`
	ContractsExpiringIn30  int64                    `json:"contracts_expiring_in_30_days"`
	ContractsExpiringIn60  int64                    `json:"contracts_expiring_in_60_days"`
	ContractsExpiringIn90  int64                    `json:"contracts_expiring_in_90_days"`
}

type DeptHeadcount struct {
	DepartmentID   string `json:"department_id"`
	DepartmentName string `json:"department_name"`
	Count          int64  `json:"count"`
}

type EmploymentTypeSplit struct {
	EmploymentType string `json:"employment_type"`
	Count          int64  `json:"count"`
}

type LeaveStatusCount struct {
	Status string `json:"status"`
	Count  int64  `json:"count"`
}

type LeaveTypeCount struct {
	LeaveType string `json:"leave_type"`
	Count     int64  `json:"count"`
}
