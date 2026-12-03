package departments

import (
	"time"

	"github.com/google/uuid"
)

// DepartmentUser is a member of a department, as GET /departments/:id/users returns it.
type DepartmentUser struct {
	ID                  uuid.UUID `json:"id"`
	FirstName           string    `json:"first_name"`
	LastName            string    `json:"last_name"`
	Email               string    `json:"email"`
	StaffNumber         string    `json:"staff_number"`
	IsDeptHead          bool      `json:"is_dept_head"`
	AssignedPermissions []string  `json:"assigned_permissions"` // department-scoped permission codes
	JoinedAt            time.Time `json:"joined_at"`            // when the user was assigned
	Role                string    `json:"role"`                 // the user's role slug
}

// Statistics are the figures of GET /departments/:id/statistics.
type Statistics struct {
	TotalMembers             int64      `json:"total_members"`
	TotalHeads               int64      `json:"total_heads"`
	TotalDocuments           int64      `json:"total_documents"`
	DocumentsPendingApproval int64      `json:"documents_pending_approval"`
	LastActivityAt           *time.Time `json:"last_activity_at"` // newest document; nil without documents
}

// UserSearchResult is one user of GET /departments/users/search.
type UserSearchResult struct {
	ID                  uuid.UUID `json:"id"`
	FirstName           string    `json:"first_name"`
	LastName            string    `json:"last_name"`
	Email               string    `json:"email"`
	StaffNumber         string    `json:"staff_number"`
	IsCurrentlyAssigned bool      `json:"is_currently_assigned"` // in the queried department, or in any when none is given
}
