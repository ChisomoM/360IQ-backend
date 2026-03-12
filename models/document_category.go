package models

import (
	"github.com/google/uuid"
)

// DocumentCategory represents a category of documents (e.g., "Academic Transcript", "ID Proof", "Payment Receipt")
type DocumentCategory struct {
	BaseModel

	Name        string `json:"name" gorm:"uniqueIndex:idx_name_dept;not null"`
	Description string `json:"description"`

	// Department that owns this category (e.g., Admissions, Finance)
	DepartmentID *uuid.UUID  `json:"department_id" gorm:"type:uuid;index;uniqueIndex:idx_name_dept"`
	Department   *Department `json:"department,omitempty" gorm:"foreignKey:DepartmentID"`

	// Configuration
	RequiresApproval bool `json:"requires_approval" gorm:"default:false"`
	RetentionPeriod  int  `json:"retention_period" gorm:"default:5"` // Years

	// Access Control
	AccessRoles []string `json:"access_roles" gorm:"type:jsonb"` // Roles that can view documents in this category
}

func (DocumentCategory) TableName() string {
	return "document_categories"
}
