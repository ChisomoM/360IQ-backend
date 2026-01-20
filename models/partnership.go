package models

import (
	"time"

	"github.com/google/uuid"
)

// Partnership represents a partnership in a tenant database
type Partnership struct {
	BaseModel
	Name           string `json:"name" gorm:"not null;index"`
	Description    string `json:"description"`
	IsSubscribable bool   `json:"is_subscribable" gorm:"default:false"`
	Status         string `json:"status" gorm:"default:'active';index"` // active, inactive

	// Creator Relationship
	CreatedByID uuid.UUID `json:"created_by_id" gorm:"type:uuid;index"`
	CreatedBy   User      `json:"created_by" gorm:"foreignKey:CreatedByID"`
}

// TeacherSubscription represents a teacher's subscription to a partnership
type TeacherSubscription struct {
	BaseModel
	TeacherID     uuid.UUID `json:"teacher_id" gorm:"type:uuid;not null"`
	PartnershipID uuid.UUID `json:"partnership_id" gorm:"type:uuid;not null"`
	Status        string    `json:"status" gorm:"default:'active'"` // active, inactive
	SubscribedAt  time.Time `json:"subscribed_at"`
}
