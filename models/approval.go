package models

import (
	"github.com/google/uuid"
)

// ApprovalRequest represents an approval request for various system actions
type ApprovalRequest struct {
	BaseModel
	Type   string `json:"type" gorm:"not null"`                  // e.g., "USER_REGISTRATION", "PARTNERSHIP_APPROVAL", "REGION_ASSIGNMENT"
	Status string `json:"status" gorm:"default:'pending';index"` // pending, approved, rejected, more_info

	// Entity Reference
	ResourceType string    `json:"resource_type" gorm:"not null"` // e.g., "users", "partnerships"
	ResourceID   uuid.UUID `json:"resource_id" gorm:"type:uuid;not null"`

	// Payload
	Payload string `json:"payload" gorm:"type:text"` // JSON data associated with the request (the 'data' in Firebase)

	// Flow Control
	CurrentLevel int    `json:"current_level" gorm:"default:1"`
	ApproverRole string `json:"approver_role" gorm:"index"`       // Role required for current level
	Priority     string `json:"priority" gorm:"default:'medium'"` // low, medium, high, urgent

	// People
	RequesterID uuid.UUID `json:"requester_id" gorm:"type:uuid;not null"`
	Requester   User      `json:"requester" gorm:"foreignKey:RequesterID"`

	// History
	History []ApprovalHistory `json:"history" gorm:"foreignKey:RequestID"`

	Reason   string `json:"reason" gorm:"type:text"`
	Comments string `json:"comments" gorm:"type:text"`
}

type ApprovalHistory struct {
	BaseModel
	RequestID uuid.UUID `json:"request_id" gorm:"type:uuid;not null;index"`
	ActorID   uuid.UUID `json:"actor_id" gorm:"type:uuid;not null"`
	Actor     User      `json:"actor" gorm:"foreignKey:ActorID"`
	Action    string    `json:"action" gorm:"not null"` // created, approved, rejected, commented
	Comment   string    `json:"comment" gorm:"type:text"`
}
