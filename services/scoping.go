package services

import (
	"backend/models"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// userHasPermission checks whether an actor has a specific permission code by looking
// up their role's permissions and applying any per-user overrides.
// It mirrors the logic in RequirePermission middleware but is scoped to a single code.
func userHasPermission(db *gorm.DB, user *models.User, code string) bool {
	if user.RoleSlug == "super_admin" {
		return true
	}

	inRole := false

	// Fast path: Role already loaded by RequirePermission middleware — no extra DB query.
	if user.Role != nil && len(user.Role.Permissions) > 0 {
		for _, p := range user.Role.Permissions {
			if p.Code == code {
				inRole = true
				break
			}
		}
	} else if user.RoleSlug != "" {
		// Slow path: Role not preloaded — fetch from DB. Roles are per-tenant;
		// we filter explicitly by the user's tenant_id rather than relying on
		// a passed-in scoped db (this function is sometimes called from
		// query-builder helpers where db is the *query*, not the connection).
		var role models.Role
		if err := db.
			Preload("Permissions").
			Where("tenant_id = ? AND slug = ? AND is_system = ?", user.TenantID, user.RoleSlug, true).
			First(&role).Error; err == nil {
			for _, p := range role.Permissions {
				if p.Code == code {
					inRole = true
					break
				}
			}
		}
	}

	// Apply overrides: an explicit deny always wins; an explicit grant adds the permission
	for _, override := range user.PermissionOverrides {
		if override.Permission.Code == code {
			return override.Granted
		}
	}

	return inRole
}

// GetEffectiveDepartmentIDs returns the set of department IDs that the user is scoped to.
//
// Returns (nil, true) when the user should see ALL departments in the tenant:
//   - RoleSlug == "super_admin"
//   - user has the "departments.view_all" permission (directly or via override)
//
// Returns (ids, false) for all other users, where ids is the union of:
//   - user.DepartmentID (their primary assignment)
//   - all IDs in user.Departments (many-to-many assignments)
func GetEffectiveDepartmentIDs(db *gorm.DB, user *models.User) ([]uuid.UUID, bool) {
	if user.RoleSlug == "super_admin" {
		return nil, true
	}

	// Fetch role by slug to check permissions. Filter explicitly by the user's
	// tenant_id; roles are per-tenant.
	if user.RoleSlug != "" {
		var role models.Role
		if err := db.
			Preload("Permissions").
			Where("tenant_id = ? AND slug = ? AND is_system = ?", user.TenantID, user.RoleSlug, true).
			First(&role).Error; err == nil {
			// Check role-level permissions
			for _, p := range role.Permissions {
				if p.Code == models.PermissionViewAllDepartments {
					return nil, true
				}
			}
		}
	}

	// Check per-user permission overrides (granted overrides take precedence over denies here
	// because we are checking for a global escalation only)
	for _, override := range user.PermissionOverrides {
		if override.Permission.Code == models.PermissionViewAllDepartments {
			if override.Granted {
				return nil, true
			}
			// An explicit deny means stop checking here
			break
		}
	}

	// Collect scoped department IDs, deduplicating
	seen := make(map[uuid.UUID]struct{})
	var ids []uuid.UUID

	if user.DepartmentID != nil {
		seen[*user.DepartmentID] = struct{}{}
		ids = append(ids, *user.DepartmentID)
	}

	for _, dept := range user.Departments {
		if _, exists := seen[dept.ID]; !exists {
			seen[dept.ID] = struct{}{}
			ids = append(ids, dept.ID)
		}
	}

	return ids, false
}

// ApplyDepartmentFilter restricts a query to only records belonging to the user's effective
// department scope. Super admins and users with the view_all_departments permission see
// everything in the tenant; all others are limited to their assigned departments.
func ApplyDepartmentFilter(query *gorm.DB, actor *models.User) *gorm.DB {
	ids, isGlobal := GetEffectiveDepartmentIDs(query, actor)
	if isGlobal {
		return query
	}

	if len(ids) == 0 {
		return query.Where("1 = 0")
	}

	return query.Where("department_id IN (?)", ids)
}

// ApplyDocumentVisibilityFilter restricts a document list query based on the actor's role
// and each document's visibility_level (public / department / restricted).
//
//   - super_admin / documents.view_all permission → all documents
//   - admin  → all docs visible to their role
//   - user → public + their depts' 'department'-level docs + own uploads
//
// Department membership is checked via the document_departments join table so that
// documents shared to multiple departments are visible to all of them.
func ApplyDocumentVisibilityFilter(query *gorm.DB, actor *models.User) *gorm.DB {
	// Users with documents.view_all (or super_admin via userHasPermission) see everything.
	if userHasPermission(query, actor, models.PermissionViewAllDocuments) {
		return query
	}

	ids, isGlobal := GetEffectiveDepartmentIDs(query, actor)
	if isGlobal {
		return query
	}

	// Default: users can see:
	//   • public documents
	//   • department-level docs whose document_departments row matches one of the user's depts
	//   • documents they uploaded themselves
	if len(ids) > 0 {
		return query.Where(
			"visibility_level = 'public' OR "+
				"(EXISTS (SELECT 1 FROM document_departments dd "+
				"WHERE dd.document_id = documents.id AND dd.department_id IN (?) AND dd.deleted_at IS NULL) "+
				"AND visibility_level IN ('public', 'department')) OR "+
				"owner_id = ?",
			ids, actor.ID,
		)
	}
	return query.Where("visibility_level = 'public' OR owner_id = ?", actor.ID)
}

// CanAccessDocument checks whether the actor may view a specific document.
// Used as the single-document gate in GetDocument.
//
// Department membership is now checked via the document_departments join table so that
// documents shared to multiple departments are accessible to members of all of them.
func CanAccessDocument(db *gorm.DB, actor *models.User, doc *models.Document) bool {
	// Users with documents.view_all (or super_admin via userHasPermission) see everything.
	if userHasPermission(db, actor, models.PermissionViewAllDocuments) {
		return true
	}

	ids, isGlobal := GetEffectiveDepartmentIDs(db, actor)
	if isGlobal {
		return true
	}

	// Owners always have access to their own documents
	if doc.OwnerID == actor.ID {
		return true
	}

	// Public documents are visible to all authenticated tenant users
	if doc.VisibilityLevel == "public" {
		return true
	}

	if len(ids) == 0 {
		return false
	}

	// Check whether the document is associated with any of the actor's departments
	// via the document_departments join table.
	var matchCount int64
	db.Model(&models.DocumentDepartment{}).
		Where("document_id = ? AND department_id IN (?) AND deleted_at IS NULL", doc.ID, ids).
		Count(&matchCount)

	if matchCount > 0 {
		if doc.VisibilityLevel == "department" {
			return true
		}
		// Restricted: only admins or users with explicit documents.view_all can access
		if doc.VisibilityLevel == "restricted" && (userHasPermission(db, actor, "documents.view_all") || actor.RoleSlug == "admin") {
			return true
		}
	}

	return false
}

// UserHasPermission is the exported form of userHasPermission for modules that
// need to check a single permission code for an already-authenticated actor.
func UserHasPermission(db *gorm.DB, user *models.User, code string) bool {
	return userHasPermission(db, user, code)
}
