package services

import (
	"backend/models"
	"encoding/json"

	"gorm.io/gorm"
)

// ApplyRegionalFilter restricts a query based on the actor's level and assigned regions
// Works for any model that has 'district' or 'province' fields
func ApplyRegionalFilter(query *gorm.DB, actor *models.User) *gorm.DB {
	if actor.Role.Level == "global" {
		return query
	}

	var regions []string
	if err := json.Unmarshal([]byte(actor.AssignedRegions), &regions); err != nil || len(regions) == 0 {
		// If no regions assigned but role is restricted, they see nothing by default
		return query.Where("1 = 0")
	}

	if actor.Role.Level == "district" {
		return query.Where("district IN ?", regions)
	}

	if actor.Role.Level == "provincial" {
		return query.Where("province IN ?", regions)
	}

	return query
}

// ApplyDepartmentFilter restricts a query to only records belonging to the user's department
// if the user is not a global/meta admin.
func ApplyDepartmentFilter(query *gorm.DB, actor *models.User) *gorm.DB {
	// Global levels see everything within the tenant
	if actor.Role.Level == "global" {
		return query
	}

	// Restricted users only see their department's data
	if actor.DepartmentID != nil {
		return query.Where("department_id = ?", actor.DepartmentID)
	}

	// If they have no department assigned but aren't global, they shouldn't see anything
	return query.Where("1 = 0")
}

// ApplyDocumentVisibilityFilter restricts a document list query based on the actor's role
// and each document's visibility_level (public / department / restricted).
//
//   - global roles (system_admin, records_authority) → all documents
//   - dept_head  → all docs in their department + all public docs
//   - staff_member → public + their dept's 'department'-level docs + own uploads
//   - finance_officer / hr_officer → public + their dept's non-restricted docs
//   - auditor → public docs + own uploads only
func ApplyDocumentVisibilityFilter(query *gorm.DB, actor *models.User) *gorm.DB {
	if actor.Role.Level == "global" {
		return query
	}

	switch actor.Role.Name {
	case "dept_head":
		if actor.DepartmentID != nil {
			return query.Where(
				"visibility_level = 'public' OR department_id = ?",
				actor.DepartmentID,
			)
		}
		return query.Where("visibility_level = 'public'")

	case "staff_member":
		if actor.DepartmentID != nil {
			return query.Where(
				"visibility_level = 'public' OR (department_id = ? AND visibility_level = 'department') OR owner_id = ?",
				actor.DepartmentID, actor.ID,
			)
		}
		return query.Where("visibility_level = 'public' OR owner_id = ?", actor.ID)

	case "finance_officer", "hr_officer":
		if actor.DepartmentID != nil {
			return query.Where(
				"visibility_level = 'public' OR (department_id = ? AND visibility_level IN ('public', 'department'))",
				actor.DepartmentID,
			)
		}
		return query.Where("visibility_level = 'public'")

	case "auditor":
		return query.Where("visibility_level = 'public' OR owner_id = ?", actor.ID)

	default:
		return query.Where("visibility_level = 'public' OR owner_id = ?", actor.ID)
	}
}

// CanAccessDocument checks whether the actor may view a specific document.
// Used as the single-document gate in GetDocument.
func CanAccessDocument(actor *models.User, doc *models.Document) bool {
	// Global roles see everything
	if actor.Role.Level == "global" {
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

	// Department-level: actor must share the same department
	if doc.VisibilityLevel == "department" && actor.DepartmentID != nil && doc.DepartmentID != nil {
		return *actor.DepartmentID == *doc.DepartmentID
	}

	// Restricted: only dept_head within the same department can access
	if doc.VisibilityLevel == "restricted" && actor.Role.Name == "dept_head" &&
		actor.DepartmentID != nil && doc.DepartmentID != nil {
		return *actor.DepartmentID == *doc.DepartmentID
	}

	return false
}
