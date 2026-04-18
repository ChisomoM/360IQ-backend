package models

import "github.com/google/uuid"

// Department represents an organizational unit within a university tenant
// Examples: Registry, Finance, HR, Academic Affairs, Library Services, ICT
type Department struct {
	BaseModel

	// Basic Information
	Name        string `json:"name" gorm:"index;not null"`
	TenantID    string `json:"tenant_id" gorm:"uniqueIndex:idx_departments_tenant_code;index;not null"`
	Code        string `json:"code" gorm:"uniqueIndex:idx_departments_tenant_code;not null"` // e.g., "REG", "FIN", "HR", "AA"
	Description string `json:"description" gorm:"type:text"`

	// Hierarchical Structure - supports sub-departments
	// Example: Finance → Procurement, Finance → Budgeting
	// NOTE: Self-referential FK cannot use constraint tag during table creation
	// The constraint is added separately after table creation in migrations
	ParentDeptID *uuid.UUID   `json:"parent_dept_id" gorm:"type:uuid;index"`
	ParentDept   *Department  `json:"parent_dept,omitempty" gorm:"foreignKey:ParentDeptID"`
	ChildDepts   []Department `json:"child_depts,omitempty" gorm:"foreignKey:ParentDeptID"`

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

// DepartmentUserPermission represents department-scoped permission assignments for a user
// This enables granting or denying specific permissions to a user within a specific department
// Unlike the global UserPermissionOverride table, this is scoped to both user and department
type DepartmentUserPermission struct {
	BaseModel
	TenantID     string    `json:"tenant_id" gorm:"uniqueIndex:idx_dept_user_perms_tenant_user_dept_code;index;not null"`
	UserID       uuid.UUID `json:"user_id" gorm:"type:uuid;uniqueIndex:idx_dept_user_perms_tenant_user_dept_code;index;not null"`
	DepartmentID uuid.UUID `json:"department_id" gorm:"type:uuid;uniqueIndex:idx_dept_user_perms_tenant_user_dept_code;index;not null"`
	PermissionCode string   `json:"permission_code" gorm:"type:varchar(255);uniqueIndex:idx_dept_user_perms_tenant_user_dept_code;not null"` // e.g., "document.read", "document.approve"
}

// TableName specifies the table name for the DepartmentUserPermission model
func (DepartmentUserPermission) TableName() string {
	return "department_user_permissions"
}
