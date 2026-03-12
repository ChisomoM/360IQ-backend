package models

import "github.com/google/uuid"

// Department represents an organizational unit within a university tenant
// Examples: Registry, Finance, HR, Academic Affairs, Library Services, ICT
type Department struct {
	BaseModel

	// Organization - which university (tenant) this department belongs to
	TenantID string `json:"tenant_id" gorm:"index;not null"`

	// Basic Information
	Name        string `json:"name" gorm:"index;not null"`
	Code        string `json:"code" gorm:"index;not null"` // e.g., "REG", "FIN", "HR", "AA"
	Description string `json:"description" gorm:"type:text"`

	// Hierarchical Structure - supports sub-departments
	// Example: Finance → Procurement, Finance → Budgeting
	ParentDeptID *uuid.UUID   `json:"parent_dept_id" gorm:"type:uuid;index"`
	ParentDept   *Department  `json:"parent_dept,omitempty" gorm:"foreignKey:ParentDeptID;constraint:OnDelete:SET NULL"`
	ChildDepts   []Department `json:"child_depts,omitempty" gorm:"foreignKey:ParentDeptID"`

	// Management - Head of Department
	HeadOfDeptID *uuid.UUID `json:"head_of_dept_id" gorm:"type:uuid;index"`
	HeadOfDept   *User      `json:"head_of_dept,omitempty" gorm:"foreignKey:HeadOfDeptID;constraint:OnDelete:SET NULL"`

	// Status
	IsActive bool `json:"is_active" gorm:"default:true;index"`

	// Relationships - these will be populated when documents/users are created
	// Users     []User     `json:"users,omitempty" gorm:"foreignKey:DepartmentID"`
	// Documents []Document `json:"documents,omitempty" gorm:"foreignKey:DepartmentID"`
}

// TableName specifies the table name for the Department model
func (Department) TableName() string {
	return "departments"
}
