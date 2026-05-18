package rbac

import (
	"github.com/google/uuid"
)

// ===== Unexported Domain Models =====

// role represents the internal role domain model
type role struct {
	ID          uuid.UUID
	TenantID    string
	Slug        string
	Name        string
	Description string
	IsSystem    bool
}

// permission represents the internal permission domain model
type permission struct {
	ID          uuid.UUID
	TenantID    string
	Code        string
	Name        string
	Description string
	IsSystem    bool
}

// ===== Exported DTOs =====

// RoleDTO represents a role in API responses.
type RoleDTO struct {
	ID          uuid.UUID        `json:"id"`
	Slug        string           `json:"slug"`
	Name        string           `json:"name"`
	Description string           `json:"description"`
	IsSystem    bool             `json:"is_system"`
	Permissions []*PermissionDTO `json:"permissions,omitempty"`
}

// PermissionDTO represents a permission in API responses.
type PermissionDTO struct {
	ID          uuid.UUID `json:"id"`
	Code        string    `json:"code"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	IsSystem    bool      `json:"is_system"`
}

// CreateRoleRequest is the request DTO for creating a role.
type CreateRoleRequest struct {
	Slug            string   `json:"slug" validate:"required"`
	Name            string   `json:"name" validate:"required"`
	Description     string   `json:"description"`
	PermissionCodes []string `json:"permission_codes"`
}

// UpdateRoleRequest is the request DTO for updating a role.
type UpdateRoleRequest struct {
	Name            string   `json:"name,omitempty"`
	Description     string   `json:"description,omitempty"`
	PermissionCodes []string `json:"permission_codes,omitempty"`
}

// PermissionCheckRequest for checking multiple permissions.
type PermissionCheckRequest struct {
	UserID          uuid.UUID `json:"user_id"`
	PermissionCodes []string  `json:"permission_codes"`
}

// PermissionCheckResponse returns permission check results.
type PermissionCheckResponse struct {
	UserID       uuid.UUID       `json:"user_id"`
	Permissions  map[string]bool `json:"permissions"`
	IsSuperAdmin bool            `json:"is_super_admin"`
}
