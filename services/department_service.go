package services

import (
	"backend/dto"
	"backend/models"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type DepartmentService struct {
}

func NewDepartmentService() *DepartmentService {
	return &DepartmentService{}
}

// CreateDepartment creates a new department record
func (s *DepartmentService) CreateDepartment(db *gorm.DB, dept *models.Department) error {
	if dept.Name == "" {
		return errors.New("department name is required")
	}
	if dept.Code == "" {
		return errors.New("department code is required")
	}

	// Check for unique code within the same tenant
	var count int64
	db.Model(&models.Department{}).Where("tenant_id = ? AND code = ?", dept.TenantID, dept.Code).Count(&count)
	if count > 0 {
		return fmt.Errorf("department with code %s already exists in this tenant", dept.Code)
	}

	return db.Create(dept).Error
}

// GetDepartment retrieves a department by ID
func (s *DepartmentService) GetDepartment(db *gorm.DB, id uuid.UUID, preload []string) (*models.Department, error) {
	var dept models.Department
	query := db.Model(&models.Department{})

	for _, p := range preload {
		query = query.Preload(p)
	}

	if err := query.First(&dept, id).Error; err != nil {
		return nil, err
	}
	return &dept, nil
}

// ListDepartments returns departments in a tenant
func (s *DepartmentService) ListDepartments(db *gorm.DB, tenantID string) ([]models.Department, error) {
	var depts []models.Department
	if err := db.Model(&models.Department{}).Where("tenant_id = ?", tenantID).Order("name asc").Find(&depts).Error; err != nil {
		return nil, err
	}
	return depts, nil
}

// UpdateDepartment updates department details
func (s *DepartmentService) UpdateDepartment(db *gorm.DB, id uuid.UUID, updates map[string]interface{}) error {
	return db.Model(&models.Department{}).Where("id = ?", id).Updates(updates).Error
}

// DeleteDepartment removes a department
func (s *DepartmentService) DeleteDepartment(db *gorm.DB, id uuid.UUID) error {
	return db.Delete(&models.Department{}, id).Error
}

// ============================================================================
// DEPARTMENT DETAILS ENDPOINTS (Phase 3: Service Layer Extensions)
// ============================================================================

// GetDepartmentUsers returns paginated users assigned to a department with their membership details
// Includes: user info, is_dept_head flag, assigned permissions, joined_at (from created_at)
func (s *DepartmentService) GetDepartmentUsers(db *gorm.DB, deptID uuid.UUID, tenantID string, page, limit int) ([]dto.DepartmentUserDTO, int64, error) {
	var users []dto.DepartmentUserDTO
	var total int64

	// Count total users assigned to this department (excluding soft-deleted)
	countQuery := db.Model(&models.UserDepartment{}).
		Where("department_id = ? AND tenant_id = ? AND deleted_at IS NULL", deptID, tenantID)
	if err := countQuery.Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to count department users: %w", err)
	}

	// Fetch users with pagination: JOIN users + user_departments + LEFT JOIN dept permissions
	// ORDER BY created_at DESC to show most recent assignments first
	if err := db.Table("users u").
		Select(
			"u.id, u.first_name, u.last_name, u.email, u.staff_number, "+
				"ud.is_dept_head, ud.created_at as joined_at, u.role_slug as role, "+
				"COALESCE(array_agg(DISTINCT dup.permission_code) FILTER (WHERE dup.permission_code IS NOT NULL), '{}') as assigned_permissions",
		).
		Joins("INNER JOIN user_departments ud ON u.id = ud.user_id").
		Joins("LEFT JOIN department_user_permissions dup ON u.id = dup.user_id AND dup.department_id = ? AND dup.deleted_at IS NULL", deptID).
		Where("ud.department_id = ? AND ud.tenant_id = ? AND ud.deleted_at IS NULL", deptID, tenantID).
		Group("u.id, ud.is_dept_head, ud.created_at, u.role_slug").
		Order("ud.created_at DESC").
		Offset((page - 1) * limit).
		Limit(limit).
		Scan(&users).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to fetch department users: %w", err)
	}

	// If no users, return empty slice to avoid nil JSON
	if users == nil {
		users = []dto.DepartmentUserDTO{}
	}

	return users, total, nil
}

// GetDepartmentStatistics returns aggregated statistics for a department
// Computes: total_members, total_heads, total_documents, documents_pending_approval, last_activity_at
func (s *DepartmentService) GetDepartmentStatistics(db *gorm.DB, deptID uuid.UUID, tenantID string) (*dto.DepartmentStatisticsDTO, error) {
	stats := &dto.DepartmentStatisticsDTO{}

	// Count total members (non-soft-deleted assignments)
	if err := db.Model(&models.UserDepartment{}).
		Where("department_id = ? AND tenant_id = ? AND deleted_at IS NULL", deptID, tenantID).
		Count(&stats.TotalMembers).Error; err != nil {
		return nil, fmt.Errorf("failed to count department members: %w", err)
	}

	// Count department heads
	if err := db.Model(&models.UserDepartment{}).
		Where("department_id = ? AND tenant_id = ? AND is_dept_head = true AND deleted_at IS NULL", deptID, tenantID).
		Count(&stats.TotalHeads).Error; err != nil {
		return nil, fmt.Errorf("failed to count department heads: %w", err)
	}

	// Count documents in department
	if err := db.Model(&models.Document{}).
		Where("department_id = ? AND tenant_id = ? AND deleted_at IS NULL", deptID, tenantID).
		Count(&stats.TotalDocuments).Error; err != nil {
		return nil, fmt.Errorf("failed to count documents: %w", err)
	}

	// Count documents with pending approval workflows
	if err := db.Table("documents d").
		Select("COUNT(DISTINCT d.id)").
		Joins("LEFT JOIN document_workflows dw ON d.id = dw.document_id").
		Where("d.department_id = ? AND d.tenant_id = ? AND d.deleted_at IS NULL AND dw.status = ?", deptID, tenantID, "pending").
		Scan(&stats.DocumentsPendingApproval).Error; err != nil {
		return nil, fmt.Errorf("failed to count pending documents: %w", err)
	}

	// Get last activity timestamp (most recent document creation in department)
	var lastActivity *time.Time
	if err := db.Model(&models.Document{}).
		Select("MAX(created_at)").
		Where("department_id = ? AND tenant_id = ? AND deleted_at IS NULL", deptID, tenantID).
		Scan(&lastActivity).Error; err != nil {
		return nil, fmt.Errorf("failed to get last activity: %w", err)
	}
	stats.LastActivityAt = lastActivity

	return stats, nil
}

// GetDepartmentDocuments returns paginated documents in a department
func (s *DepartmentService) GetDepartmentDocuments(db *gorm.DB, deptID uuid.UUID, tenantID string, page, limit int) ([]models.Document, int64, error) {
	var documents []models.Document
	var total int64

	// Count total documents in department
	if err := db.Model(&models.Document{}).
		Where("department_id = ? AND tenant_id = ? AND deleted_at IS NULL", deptID, tenantID).
		Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to count documents: %w", err)
	}

	// Fetch documents with pagination
	if err := db.Where("department_id = ? AND tenant_id = ? AND deleted_at IS NULL", deptID, tenantID).
		Order("created_at DESC").
		Offset((page - 1) * limit).
		Limit(limit).
		Find(&documents).Error; err != nil {
		return nil, 0, fmt.Errorf("failed to fetch documents: %w", err)
	}

	if documents == nil {
		documents = []models.Document{}
	}

	return documents, total, nil
}

// AssignUsersToDepartment bulk assigns multiple users to a department
// Sets is_dept_head = false by default for new assignments
// Safely handles existing assignments (upsert behavior)
func (s *DepartmentService) AssignUsersToDepartment(db *gorm.DB, deptID uuid.UUID, tenantID string, userIDs []uuid.UUID) error {
	if len(userIDs) == 0 {
		return errors.New("at least one user ID is required")
	}

	// Verify all user IDs exist in this tenant before assigning
	var userCount int64
	if err := db.Model(&models.User{}).
		Where("id IN ? AND tenant_id = ?", userIDs, tenantID).
		Count(&userCount).Error; err != nil {
		return fmt.Errorf("failed to validate users: %w", err)
	}
	if userCount != int64(len(userIDs)) {
		return fmt.Errorf("one or more user IDs do not exist in this tenant")
	}

	// Bulk insert or ignore (idempotent): create UserDepartment records for each user
	// Using InsertIgnore to skip if user is already assigned (unique constraint: tenant_id, user_id, department_id)
	assignments := make([]models.UserDepartment, len(userIDs))
	for i, userID := range userIDs {
		assignments[i] = models.UserDepartment{
			TenantID:     tenantID,
			UserID:       userID,
			DepartmentID: deptID,
			IsDeptHead:   false, // Default: not a head
		}
	}

	// Use OnConflict to upsert: if assignment exists (unique constraint), do nothing
	if err := db.Clauses(clause.OnConflict{DoNothing: true}).
		Create(&assignments).Error; err != nil {
		return fmt.Errorf("failed to assign users to department: %w", err)
	}

	return nil
}

// RemoveUserFromDepartment soft-deletes a user's assignment to a department
// Also cascades to remove any department-scoped permissions for this user
func (s *DepartmentService) RemoveUserFromDepartment(db *gorm.DB, deptID uuid.UUID, userID uuid.UUID, tenantID string) error {
	// Verify user is assigned to this department
	var assignment models.UserDepartment
	if err := db.Where("department_id = ? AND user_id = ? AND tenant_id = ? AND deleted_at IS NULL", deptID, userID, tenantID).
		First(&assignment).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("user is not assigned to this department")
		}
		return fmt.Errorf("failed to verify assignment: %w", err)
	}

	// Soft-delete the user_departments record
	if err := db.Model(&models.UserDepartment{}).
		Where("department_id = ? AND user_id = ? AND tenant_id = ?", deptID, userID, tenantID).
		Update("deleted_at", time.Now()).Error; err != nil {
		return fmt.Errorf("failed to remove user from department: %w", err)
	}

	// Also cascade: soft-delete any department-scoped permissions for this user
	if err := db.Model(&models.DepartmentUserPermission{}).
		Where("department_id = ? AND user_id = ? AND tenant_id = ?", deptID, userID, tenantID).
		Update("deleted_at", time.Now()).Error; err != nil {
		return fmt.Errorf("failed to cascade delete permissions: %w", err)
	}

	return nil
}

// ToggleDepartmentHead toggles the is_dept_head flag for a user in a department
// Verifies user is assigned to the department before updating
func (s *DepartmentService) ToggleDepartmentHead(db *gorm.DB, deptID uuid.UUID, userID uuid.UUID, tenantID string, isDeptHead bool) error {
	// Verify user is assigned to this department and not soft-deleted
	var assignment models.UserDepartment
	if err := db.Where("department_id = ? AND user_id = ? AND tenant_id = ? AND deleted_at IS NULL", deptID, userID, tenantID).
		First(&assignment).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("user is not assigned to this department")
		}
		return fmt.Errorf("failed to verify assignment: %w", err)
	}

	// Update the flag
	if err := db.Model(&models.UserDepartment{}).
		Where("id = ?", assignment.ID).
		Update("is_dept_head", isDeptHead).Error; err != nil {
		return fmt.Errorf("failed to update head status: %w", err)
	}

	return nil
}

// UpdateUserDepartmentPermissions updates the set of department-scoped permissions for a user
// Implements: delete old permissions, insert new ones (idempotent via upsert)
func (s *DepartmentService) UpdateUserDepartmentPermissions(db *gorm.DB, deptID uuid.UUID, userID uuid.UUID, tenantID string, permissionCodes []string) error {
	// Verify user is assigned to the department
	var assignment models.UserDepartment
	if err := db.Where("department_id = ? AND user_id = ? AND tenant_id = ? AND deleted_at IS NULL", deptID, userID, tenantID).
		First(&assignment).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("user is not assigned to this department")
		}
		return fmt.Errorf("failed to verify assignment: %w", err)
	}

	// Start transaction for atomic delete + insert
	return db.Transaction(func(tx *gorm.DB) error {
		// Delete existing department-scoped permissions for this user
		if err := tx.Where("department_id = ? AND user_id = ? AND tenant_id = ?", deptID, userID, tenantID).
			Delete(&models.DepartmentUserPermission{}).Error; err != nil {
			return fmt.Errorf("failed to delete existing permissions: %w", err)
		}

		// If no permissions to grant, return (delete-only operation)
		if len(permissionCodes) == 0 {
			return nil
		}

		// Trim/normalize permission codes and create new records
		permissions := make([]models.DepartmentUserPermission, len(permissionCodes))
		for i, code := range permissionCodes {
			permissions[i] = models.DepartmentUserPermission{
				TenantID:       tenantID,
				UserID:         userID,
				DepartmentID:   deptID,
				PermissionCode: strings.TrimSpace(code),
			}
		}

		// Insert new permissions
		if err := tx.Create(&permissions).Error; err != nil {
			return fmt.Errorf("failed to insert new permissions: %w", err)
		}

		return nil
	})
}

// SearchUsersForDepartment searches for users globally or scoped to a department
// Returns users with is_currently_assigned flag indicating if they're in the queried department
// If deptID is nil/empty, performs global search; otherwise scopes to that department
func (s *DepartmentService) SearchUsersForDepartment(db *gorm.DB, tenantID, deptID string, query string, limit int) ([]dto.UserSearchResultDTO, error) {
	var results []dto.UserSearchResultDTO

	// Parse deptID if provided
	var deptUUID *uuid.UUID
	if deptID != "" && deptID != "null" {
		id, err := uuid.Parse(deptID)
		if err != nil {
			return nil, fmt.Errorf("invalid department ID: %w", err)
		}
		deptUUID = &id
	}

	// Normalize search query (trim whitespace, uppercase for case-insensitive matching)
	searchQuery := "%" + strings.ToLower(strings.TrimSpace(query)) + "%"

	// Build query: search users by first_name, last_name, email
	// LEFT JOIN user_departments to check assignment status
	baseQuery := db.Table("users u").
		Select(
			"u.id, u.first_name, u.last_name, u.email, u.staff_number, "+
				"CASE WHEN ud.id IS NOT NULL THEN true ELSE false END as is_currently_assigned",
		).
		Where("u.tenant_id = ?", tenantID).
		Where("LOWER(u.first_name) LIKE ? OR LOWER(u.last_name) LIKE ? OR LOWER(u.email) LIKE ?",
			searchQuery, searchQuery, searchQuery)

	// If department ID provided, compute is_currently_assigned specifically for that department
	if deptUUID != nil {
		baseQuery = baseQuery.Joins(
			"LEFT JOIN user_departments ud ON u.id = ud.user_id AND ud.department_id = ? AND ud.deleted_at IS NULL",
			*deptUUID,
		)
	} else {
		// Global search: just check if user has any active department assignment
		baseQuery = baseQuery.Joins(
			"LEFT JOIN user_departments ud ON u.id = ud.user_id AND ud.deleted_at IS NULL",
		).
			Group("u.id, ud.id")
	}

	if err := baseQuery.
		Order("u.first_name ASC, u.last_name ASC").
		Limit(limit).
		Scan(&results).Error; err != nil {
		return nil, fmt.Errorf("failed to search users: %w", err)
	}

	if results == nil {
		results = []dto.UserSearchResultDTO{}
	}

	return results, nil
}
