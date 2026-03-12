package models

import (
	"time"

	"github.com/google/uuid"
)

// DocumentWorkflow represents a multi-step approval internal workflow for a document
type DocumentWorkflow struct {
	BaseModel

	// Reference to the document being approved
	DocumentID uuid.UUID `json:"document_id" gorm:"type:uuid;index;not null"`
	Document   Document  `json:"document" gorm:"foreignKey:DocumentID;constraint:OnDelete:CASCADE"`

	// Workflow Details
	WorkflowType     string `json:"workflow_type" gorm:"not null"`         // e.g., "approval", "review", "legal_clearance"
	Status           string `json:"status" gorm:"default:'pending';index"` // pending, approved, rejected, cancelled
	CurrentStepIndex int    `json:"current_step_index" gorm:"default:0"`
	TotalSteps       int    `json:"total_steps" gorm:"not null"`

	// Initiator
	InitiatedByID uuid.UUID `json:"initiated_by_id" gorm:"type:uuid;not null"`
	InitiatedBy   User      `json:"initiated_by" gorm:"foreignKey:InitiatedByID;constraint:OnDelete:RESTRICT"`

	// Completion
	CompletedAt *time.Time `json:"completed_at"`

	// Relationships
	Steps []WorkflowStep `json:"steps,omitempty" gorm:"foreignKey:WorkflowID"`
}

// WorkflowStep represents a single step in a document workflow
type WorkflowStep struct {
	BaseModel

	// Reference to parent workflow
	WorkflowID uuid.UUID        `json:"workflow_id" gorm:"type:uuid;index;not null"`
	Workflow   DocumentWorkflow `json:"workflow" gorm:"foreignKey:WorkflowID;constraint:OnDelete:CASCADE"`
	StepNumber int              `json:"step_number" gorm:"not null"`

	// Approver requirements (can be a role or a specific user)
	ApproverRoleID uuid.UUID  `json:"approver_role_id" gorm:"type:uuid;not null"`
	ApproverRole   Role       `json:"approver_role" gorm:"foreignKey:ApproverRoleID;constraint:OnDelete:RESTRICT"`
	ApproverUserID *uuid.UUID `json:"approver_user_id" gorm:"type:uuid;index"` // Optional specific user
	ApproverUser   *User      `json:"approver_user,omitempty" gorm:"foreignKey:ApproverUserID;constraint:OnDelete:SET NULL"`

	// Status
	Status       string     `json:"status" gorm:"default:'pending';index"` // pending, approved, rejected
	ApprovedAt   *time.Time `json:"approved_at"`
	ApprovedByID *uuid.UUID `json:"approved_by_id" gorm:"type:uuid"`
	ApprovedBy   *User      `json:"approved_by,omitempty" gorm:"foreignKey:ApprovedByID;constraint:OnDelete:SET NULL"`

	Comments string `json:"comments" gorm:"type:text"`
}

// TableName methods
func (DocumentWorkflow) TableName() string {
	return "document_workflows"
}

func (WorkflowStep) TableName() string {
	return "workflow_steps"
}
