package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// AuditLog represents a log of user activity
type AuditLog struct {
	ID         uuid.UUID `json:"id" gorm:"type:uuid;primaryKey"`
	UserID     uuid.UUID `json:"user_id" gorm:"type:uuid;index"`
	User       User      `json:"user" gorm:"foreignKey:UserID"`
	Action     string    `json:"action" gorm:"index"`      // e.g., "LOGIN", "UPDATE_PROFILE"
	Resource   string    `json:"resource" gorm:"index"`    // e.g., "users", "partnerships"
	ResourceID string    `json:"resource_id"`              // ID of the affected resource
	Details    string    `json:"details" gorm:"type:text"` // JSON or text details
	IPAddress  string    `json:"ip_address"`
	UserAgent  string    `json:"user_agent"`
	CreatedAt  time.Time `json:"created_at" gorm:"index"`
}

// BeforeCreate hook to generate a new UUID for the primary key
func (a *AuditLog) BeforeCreate(tx *gorm.DB) (err error) {
	if a.ID == uuid.Nil {
		a.ID = uuid.New()
	}
	return
}
