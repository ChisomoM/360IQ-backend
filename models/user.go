package models

import (
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Role represents a fixed system role (super_admin, admin, user)
type Role struct {
	BaseModel
	Name        string       `json:"name" gorm:"uniqueIndex:idx_roles_multi_tenant_scoped_name;not null"`
	TenantID    string       `json:"tenant_id" gorm:"uniqueIndex:idx_roles_multi_tenant_scoped_name;uniqueIndex:idx_roles_multi_tenant_scoped_slug;index;not null"`
	Slug        string       `json:"slug" gorm:"uniqueIndex:idx_roles_multi_tenant_scoped_slug;not null"` // super_admin, admin, user
	Description string       `json:"description"`
	IsSystem    bool         `json:"is_system" gorm:"default:false"` // true for fixed system roles
	IsDefault   bool         `json:"is_default" gorm:"default:false"`
	Permissions []Permission `json:"permissions" gorm:"many2many:role_permissions;"`
}

// Permission represents a granular permission in Resource.Action format
type Permission struct {
	BaseModel
	Code        string `json:"code" gorm:"uniqueIndex:idx_permissions_multi_tenant_scoped_code;not null"` // e.g., "users.read", "documents.export"
	TenantID    string `json:"tenant_id" gorm:"uniqueIndex:idx_permissions_multi_tenant_scoped_code;index;not null"`
	Description string `json:"description"`

	// Virtual fields for frontend compatibility - split from Code via AfterFind hook
	// These fields are NOT persisted to the database (gorm:"-" tag)
	// Strategy: Maintain as-is for API compatibility; consolidate into DTOs in future refactoring
	Resource string `json:"resource" gorm:"-"`
	Action   string `json:"action" gorm:"-"`
}

// AfterFind hook to split Code into Resource and Action
func (p *Permission) AfterFind(tx *gorm.DB) (err error) {
	parts := strings.SplitN(p.Code, ".", 2)
	if len(parts) == 2 {
		p.Resource = parts[0]
		p.Action = parts[1]
	} else {
		p.Resource = "system"
		p.Action = p.Code
	}
	return nil
}

// AccountType defines the type of user account
type AccountType string

const (
	AccountTypeStaff   AccountType = "staff"
	AccountTypeStudent AccountType = "student"
	AccountTypeAdmin   AccountType = "admin"
)

// PermissionViewAllDepartments is the permission code that grants org-wide data visibility.
// Users with this permission (or the super_admin role) bypass per-department scoping.
const PermissionViewAllDepartments = "departments.view_all"

// PermissionViewAllDocuments is the permission code that grants full document visibility
// across all departments and ownership levels. Without it, non-admin users only see
// their own uploads, public documents, and department-scoped documents.
const PermissionViewAllDocuments = "documents.view_all"

// User represents a user in a tenant database
type User struct {
	BaseModel
	Email        string      `json:"email" gorm:"uniqueIndex:idx_users_tenant_email;not null"`
	TenantID     string      `json:"tenant_id" gorm:"uniqueIndex:idx_users_tenant_email;index;not null"`
	PasswordHash string      `json:"-" gorm:"not null"`
	AccountType  AccountType `json:"account_type" gorm:"default:'staff';index"` // staff, student, admin
	FirstName    string      `json:"first_name"`
	LastName     string      `json:"last_name"`

	// Role Assignment - RBAC system (single source of truth)
	RoleSlug string `json:"role_slug" gorm:"index;not null;default:'user'"` // super_admin, admin, user
	Role     *Role  `json:"role,omitempty" gorm:"foreignKey:TenantID,RoleSlug;references:TenantID,Slug"`

	// Permission Overrides - per-user permission exceptions
	PermissionOverrides []UserPermissionOverride `json:"permission_overrides,omitempty" gorm:"foreignKey:UserID"`

	// Department Assignments - many-to-many for admins
	Departments []Department `json:"departments,omitempty" gorm:"many2many:user_departments;"`

	// University-specific Fields (360IQ)
	StaffNumber  string      `json:"staff_number" gorm:"index"`            // University staff ID
	DepartmentID *uuid.UUID  `json:"department_id" gorm:"type:uuid;index"` // Foreign key to Department (single primary dept)
	Department   *Department `json:"department,omitempty" gorm:"foreignKey:DepartmentID"`
	Position     string      `json:"position"`

	IsActive    bool       `json:"is_active" gorm:"default:true;index"`
	// DisabledByOnboarding marks users a suspension or deactivation switched off, so reactivating restores exactly those.
	DisabledByOnboarding bool `json:"-" gorm:"default:false"`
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

	NRCFront string `json:"nrc_front"`
	NRCBack  string `json:"nrc_back"`
}

// UserPermissionOverride represents per-user permission exceptions (grant or deny)
type UserPermissionOverride struct {
	BaseModel
	TenantID     string     `json:"tenant_id" gorm:"uniqueIndex:idx_overrides_tenant_user_permission;index;not null"`
	UserID       uuid.UUID  `json:"user_id" gorm:"type:uuid;uniqueIndex:idx_overrides_tenant_user_permission;index;not null"`
	User         User       `json:"user" gorm:"foreignKey:UserID;constraint:OnDelete:CASCADE"`
	PermissionID uuid.UUID  `json:"permission_id" gorm:"type:uuid;uniqueIndex:idx_overrides_tenant_user_permission;index;not null"`
	Permission   Permission `json:"permission" gorm:"foreignKey:PermissionID;constraint:OnDelete:CASCADE"`
	Granted      bool       `json:"granted"` // true = grant, false = deny
}

// UserDepartment represents many-to-many relationship between users and departments
type UserDepartment struct {
	BaseModel
	TenantID     string     `json:"tenant_id" gorm:"uniqueIndex:idx_user_departments_tenant_user_dept;index;not null"`
	UserID       uuid.UUID  `json:"user_id" gorm:"type:uuid;uniqueIndex:idx_user_departments_tenant_user_dept;index;not null"`
	User         User       `json:"user" gorm:"foreignKey:UserID;constraint:OnDelete:CASCADE"`
	DepartmentID uuid.UUID  `json:"department_id" gorm:"type:uuid;uniqueIndex:idx_user_departments_tenant_user_dept;index;not null"`
	Department   Department `json:"department" gorm:"foreignKey:DepartmentID;constraint:OnDelete:CASCADE"`
	IsDeptHead   bool       `json:"is_dept_head" gorm:"default:false;not null"` // Flag indicating if user is a head of this department
}

// MakerCheckerRule defines approval workflow requirements for sensitive actions
type MakerCheckerRule struct {
	BaseModel
	TenantID          string `json:"tenant_id" gorm:"uniqueIndex:idx_mc_rules_tenant_action;index;not null"`
	Name              string `json:"name" gorm:"not null"`
	ActionCode        string `json:"action_code" gorm:"uniqueIndex:idx_mc_rules_tenant_action;not null"` // e.g., "user.create", "document.delete"
	RequiredApprovals int    `json:"required_approvals" gorm:"not null;default:1"`                       // 1-5
	ApproverSlug      string `json:"approver_slug" gorm:"not null"`                                      // role slug required for approval (admin, super_admin)
	IsActive          bool   `json:"is_active" gorm:"default:true;index"`

	// Virtual fields for frontend compatibility - split from ActionCode via AfterFind hook
	// These fields are NOT persisted to the database (gorm:"-" tag)
	// Strategy: Maintain as-is for API compatibility; consolidate into DTOs in future refactoring
	Resource string `json:"resource" gorm:"-"`
	Action   string `json:"action" gorm:"-"`
}

// AfterFind hook to split ActionCode into Resource and Action
func (r *MakerCheckerRule) AfterFind(tx *gorm.DB) (err error) {
	parts := strings.SplitN(r.ActionCode, ".", 2)
	if len(parts) == 2 {
		r.Resource = parts[0]
		r.Action = parts[1]
	} else {
		r.Resource = r.ActionCode
		r.Action = r.ActionCode
	}
	return nil
}

// MakerCheckerRequestStatus represents the state of a maker-checker request
type MakerCheckerRequestStatus string

const (
	MCRequestPending  MakerCheckerRequestStatus = "pending"
	MCRequestApproved MakerCheckerRequestStatus = "approved"
	MCRequestRejected MakerCheckerRequestStatus = "rejected"
	MCRequestExecuted MakerCheckerRequestStatus = "executed"
)

// MakerCheckerRequest represents a request requiring approval
type MakerCheckerRequest struct {
	BaseModel
	TenantID        string                    `json:"tenant_id" gorm:"index;not null"`
	ActionCode      string                    `json:"action_code" gorm:"index;not null"`
	InitiatorUserID uuid.UUID                 `json:"initiator_user_id" gorm:"type:uuid;index;not null"`
	InitiatorUser   User                      `json:"initiator_user" gorm:"foreignKey:InitiatorUserID;constraint:OnDelete:CASCADE"`
	ResourceID      *uuid.UUID                `json:"resource_id" gorm:"type:uuid;index"` // nullable
	ResourceType    string                    `json:"resource_type" gorm:"index"`
	Status          MakerCheckerRequestStatus `json:"status" gorm:"default:'pending';index"`
	ExecutedAt      *time.Time                `json:"executed_at"`
	Reason          string                    `json:"reason" gorm:"type:text"`
	Approvals       []MakerCheckerApproval    `json:"approvals,omitempty" gorm:"foreignKey:RequestID"`
	RequestData     string                    `json:"request_data" gorm:"type:jsonb"` // Store original request payload

	// Virtual fields for frontend compatibility - split from ActionCode via AfterFind hook
	// These fields are NOT persisted to the database (gorm:"-" tag)
	// Strategy: Maintain as-is for API compatibility; consolidate into DTOs in future refactoring
	Resource string `json:"resource" gorm:"-"`
	Action   string `json:"action" gorm:"-"`
}

// AfterFind hook to split ActionCode into Resource and Action
func (r *MakerCheckerRequest) AfterFind(tx *gorm.DB) (err error) {
	parts := strings.SplitN(r.ActionCode, ".", 2)
	if len(parts) == 2 {
		r.Resource = parts[0]
		r.Action = parts[1]
	} else {
		r.Resource = r.ResourceType
		r.Action = r.ActionCode
	}
	return nil
}

// MakerCheckerApproval represents a single approval/rejection on a request
type MakerCheckerApproval struct {
	BaseModel
	TenantID       string              `json:"tenant_id" gorm:"index;not null"`
	RequestID      uuid.UUID           `json:"request_id" gorm:"type:uuid;index;not null"`
	Request        MakerCheckerRequest `json:"request" gorm:"foreignKey:RequestID;constraint:OnDelete:CASCADE"`
	ApproverUserID uuid.UUID           `json:"approver_user_id" gorm:"type:uuid;index;not null"`
	ApproverUser   User                `json:"approver_user" gorm:"foreignKey:ApproverUserID;constraint:OnDelete:CASCADE"`
	Approved       bool                `json:"approved"` // true = approve, false = reject
	Comment        string              `json:"comment" gorm:"type:text"`
}
