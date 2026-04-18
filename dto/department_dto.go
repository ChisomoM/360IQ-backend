package dto

import (
	"github.com/google/uuid"
	"time"
)

// DepartmentUserDTO represents a user assigned to a department with their membership details
// Used in GET /departments/:id/users response
type DepartmentUserDTO struct {
	ID                   uuid.UUID `json:"id"`
	FirstName            string    `json:"first_name"`
	LastName             string    `json:"last_name"`
	Email                string    `json:"email"`
	StaffNumber          string    `json:"staff_number"`
	IsDeptHead           bool      `json:"is_dept_head"`
	AssignedPermissions  []string  `json:"assigned_permissions"` // Flattened list of permission codes for this user in this department
	JoinedAt             time.Time `json:"joined_at"`            // When the user was assigned to this department
	Role                 string    `json:"role"`                 // User's role slug (e.g., "admin", "user")
}

// DepartmentStatisticsDTO represents aggregated statistics for a department
// Used in GET /departments/:id/statistics response
// All counts are computed server-side to avoid N+1 queries and ensure consistency
type DepartmentStatisticsDTO struct {
	TotalMembers              int64      `json:"total_members"`               // Count of users assigned to this department (excluding soft-deleted)
	TotalHeads                int64      `json:"total_heads"`                 // Count of users marked as department heads
	TotalDocuments            int64      `json:"total_documents"`             // Count of documents in this department
	DocumentsPendingApproval  int64      `json:"documents_pending_approval"`  // Count of documents with workflow status = 'pending'
	LastActivityAt            *time.Time `json:"last_activity_at"`            // Timestamp of the most recent document creation/modification in this department (nullable if no documents)
}

// UserSearchResultDTO represents a user in search results with assignment context
// Used in GET /departments/users/search response
// Includes a flag indicating whether the user is currently assigned to the queried department
type UserSearchResultDTO struct {
	ID                  uuid.UUID `json:"id"`
	FirstName           string    `json:"first_name"`
	LastName            string    `json:"last_name"`
	Email               string    `json:"email"`
	StaffNumber         string    `json:"staff_number"`
	IsCurrentlyAssigned bool      `json:"is_currently_assigned"` // true if user is already assigned to the queried department
}
