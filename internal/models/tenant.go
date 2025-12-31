package models

import (
	"time"

	"gorm.io/gorm"
)

// Role represents a user role
type Role struct {
	ID          uint           `json:"id" gorm:"primaryKey"`
	Name        string         `json:"name" gorm:"uniqueIndex;not null"`
	Description string         `json:"description"`
	Permissions []Permission   `json:"permissions" gorm:"many2many:role_permissions;"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
	DeletedAt   gorm.DeletedAt `json:"-" gorm:"index"`
}

// Permission represents a granular permission
type Permission struct {
	ID          uint           `json:"id" gorm:"primaryKey"`
	Code        string         `json:"code" gorm:"uniqueIndex;not null"` // e.g., "users:read", "users:write"
	Description string         `json:"description"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
	DeletedAt   gorm.DeletedAt `json:"-" gorm:"index"`
}

// User represents a user in a tenant database
type User struct {
	ID             uint           `json:"id" gorm:"primaryKey"`
	Email          string         `json:"email" gorm:"uniqueIndex;not null"`
	PasswordHash   string         `json:"-" gorm:"not null"`
	FirstName      string         `json:"first_name"`
	LastName       string         `json:"last_name"`
	
	// Role Relationship through Foreign Key
	RoleID         uint           `json:"role_id" gorm:"index"`
	Role           Role           `json:"role" gorm:"foreignKey:RoleID"`
	
	IsActive       bool           `json:"is_active" gorm:"default:true;index"`
	IsVerified     bool           `json:"is_verified" gorm:"default:false"`
	AssignedRegions string         `json:"assigned_regions" gorm:"type:jsonb"` // JSON array
	MyReferralCode string         `json:"my_referral_code" gorm:"uniqueIndex"`
	CreatedAt      time.Time      `json:"created_at"`
	UpdatedAt      time.Time      `json:"updated_at"`
	DeletedAt      gorm.DeletedAt `json:"-" gorm:"index"`
}

// Partnership represents a partnership in a tenant database
type Partnership struct {
	ID          uint           `json:"id" gorm:"primaryKey"`
	Name        string         `json:"name" gorm:"not null;index"`
	Description string         `json:"description"`
	IsSubscribable bool        `json:"is_subscribable" gorm:"default:false"`
	Status      string         `json:"status" gorm:"default:'active';index"` // active, inactive
	
	// Creator Relationship
	CreatedByID uint           `json:"created_by_id" gorm:"index"`
	CreatedBy   User           `json:"created_by" gorm:"foreignKey:CreatedByID"`
	
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
	DeletedAt   gorm.DeletedAt `json:"-" gorm:"index"`
}

// TeacherSubscription represents a teacher's subscription to a partnership
type TeacherSubscription struct {
	ID           uint           `json:"id" gorm:"primaryKey"`
	TeacherID    uint           `json:"teacher_id" gorm:"not null"`
	PartnershipID uint          `json:"partnership_id" gorm:"not null"`
	Status       string         `json:"status" gorm:"default:'active'"` // active, inactive
	SubscribedAt time.Time      `json:"subscribed_at"`
	CreatedAt    time.Time      `json:"created_at"`
	UpdatedAt    time.Time      `json:"updated_at"`
	DeletedAt    gorm.DeletedAt `json:"-" gorm:"index"`
}

// Blog represents a blog post
type Blog struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	Title     string         `json:"title" gorm:"not null"`
	Content   string         `json:"content" gorm:"type:text"`
	Published bool           `json:"published" gorm:"default:false"`
	CreatedBy uint           `json:"created_by"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`
}

// Referral represents a referral
type Referral struct {
	ID            uint           `json:"id" gorm:"primaryKey"`
	ReferrerID    uint           `json:"referrer_id" gorm:"not null"`
	ReferredEmail string         `json:"referred_email" gorm:"not null"`
	Status        string         `json:"status" gorm:"default:'pending'"` // pending, completed
	CreatedAt     time.Time      `json:"created_at"`
	UpdatedAt     time.Time      `json:"updated_at"`
	DeletedAt     gorm.DeletedAt `json:"-" gorm:"index"`
}

// ApprovalRequest represents an approval request
type ApprovalRequest struct {
	ID          uint           `json:"id" gorm:"primaryKey"`
	RequesterID uint           `json:"requester_id" gorm:"not null"`
	Type        string         `json:"type" gorm:"not null"` // e.g., region_approval
	Status      string         `json:"status" gorm:"default:'pending'"` // pending, approved, rejected
	ApproverRole string         `json:"approver_role"`
	Comments    string         `json:"comments" gorm:"type:text"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
	DeletedAt   gorm.DeletedAt `json:"-" gorm:"index"`
}