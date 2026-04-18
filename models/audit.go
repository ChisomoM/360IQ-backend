package models

import (
	"github.com/google/uuid"
)

// AuditLog represents a log of user activity
type AuditLog struct {
	TenantBaseModel
	UserID     uuid.UUID `json:"user_id" gorm:"type:uuid;index"`
	User       *User     `json:"user,omitempty" gorm:"foreignKey:UserID"`
	Action     string    `json:"action" gorm:"index"`      // e.g., "LOGIN", "UPDATE_PROFILE"
	Resource   string    `json:"resource" gorm:"index"`    // e.g., "users", "partnerships"
	ResourceID string    `json:"resource_id"`              // ID of the affected resource
	Details    string    `json:"details" gorm:"type:text"` // JSON or text details
	IPAddress  string    `json:"ip_address"`
	UserAgent  string    `json:"user_agent"`
}
