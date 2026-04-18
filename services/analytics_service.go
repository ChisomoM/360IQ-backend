package services

import (
	"backend/models"
	"fmt"
	"time"

	"gorm.io/gorm"
)

type AnalyticsService struct{}

func NewAnalyticsService() *AnalyticsService {
	return &AnalyticsService{}
}

// scopeDocumentQuery restricts to the actor's primary department when they are not a global user.
// Uses the document_departments join table (is_primary = true) as the canonical attribution.
func scopeDocumentQuery(query *gorm.DB, actor *models.User) *gorm.DB {
	// Super admins and admins have global access
	if actor.RoleSlug == "super_admin" || actor.RoleSlug == "admin" {
		return query
	}
	// Regular users are scoped to their primary department
	if actor.DepartmentID != nil {
		return query.Where(
			"EXISTS (SELECT 1 FROM document_departments dd WHERE dd.document_id = documents.id AND dd.department_id = ? AND dd.is_primary = true AND dd.deleted_at IS NULL)",
			actor.DepartmentID,
		)
	}
	return query
}

// GetDashboardStats returns aggregated document analytics.
func (s *AnalyticsService) GetDashboardStats(db *gorm.DB, tenantID string, actor *models.User) (*models.DocDashboardStats, error) {
	stats := &models.DocDashboardStats{}

	base := db.Model(&models.Document{}).Where("status != ?", "deleted")
	base = scopeDocumentQuery(base, actor)

	// ── Totals ────────────────────────────────────────────────────────────────
	base.Count(&stats.TotalDocuments)
	base.Where("status = ?", "active").Count(&stats.TotalActive)
	base.Where("status = ?", "archived").Count(&stats.TotalArchived)

	// ── By Type ───────────────────────────────────────────────────────────────
	var typeRows []struct {
		DocumentType string `gorm:"column:document_type"`
		Count        int64  `gorm:"column:count"`
	}
	base.Select("document_type, count(*) as count").Group("document_type").Scan(&typeRows)
	for _, r := range typeRows {
		stats.ByType = append(stats.ByType, models.DocCountByKey{Key: r.DocumentType, Count: r.Count})
	}

	// ── By Status ─────────────────────────────────────────────────────────────
	var statusRows []struct {
		Status string `gorm:"column:status"`
		Count  int64  `gorm:"column:count"`
	}
	base.Select("status, count(*) as count").Group("status").Scan(&statusRows)
	for _, r := range statusRows {
		stats.ByStatus = append(stats.ByStatus, models.DocCountByKey{Key: r.Status, Count: r.Count})
	}

	// ── By Visibility ──────────────────────────────────────────────────────────
	var visRows []struct {
		VisibilityLevel string `gorm:"column:visibility_level"`
		Count           int64  `gorm:"column:count"`
	}
	base.Select("visibility_level, count(*) as count").Group("visibility_level").Scan(&visRows)
	for _, r := range visRows {
		stats.ByVisibility = append(stats.ByVisibility, models.DocCountByKey{Key: r.VisibilityLevel, Count: r.Count})
	}

	// ── Upload Trend (last 6 months) ──────────────────────────────────────────
	now := time.Now()
	stats.UploadTrend = []models.TrendData{}
	for i := 5; i >= 0; i-- {
		t := now.AddDate(0, -i, 0)
		monthStart := time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, t.Location())
		monthEnd := monthStart.AddDate(0, 1, 0)
		var count int64
		base.Where("created_at >= ? AND created_at < ?", monthStart, monthEnd).Count(&count)
		stats.UploadTrend = append(stats.UploadTrend, models.TrendData{
			Month: t.Format("Jan 2006"),
			Count: count,
		})
	}

	// ── By Department (primary attribution via document_departments) ───────────
	var deptRows []struct {
		DepartmentID   string `gorm:"column:department_id"`
		DepartmentName string `gorm:"column:department_name"`
		TotalDocuments int64  `gorm:"column:total_documents"`
		Restricted     int64  `gorm:"column:restricted"`
		Public         int64  `gorm:"column:public"`
	}
	db.Model(&models.Document{}).
		Where("documents.status != ?", "deleted").
		Where("documents.tenant_id = ?", tenantID).
		Joins("JOIN document_departments dd ON dd.document_id = documents.id AND dd.is_primary = true AND dd.deleted_at IS NULL").
		Joins("JOIN departments ON departments.id = dd.department_id AND departments.tenant_id = ?", tenantID).
		Select("departments.id::text as department_id, departments.name as department_name, count(*) as total_documents, sum(case when documents.visibility_level = 'restricted' then 1 else 0 end) as restricted, sum(case when documents.visibility_level = 'public' then 1 else 0 end) as public").
		Group("departments.id, departments.name").
		Scan(&deptRows)
	for _, r := range deptRows {
		if r.DepartmentName == "" {
			continue
		}
		stats.ByDepartment = append(stats.ByDepartment, models.DeptDocStats{
			DepartmentID:   r.DepartmentID,
			DepartmentName: r.DepartmentName,
			TotalDocuments: r.TotalDocuments,
			Restricted:     r.Restricted,
			Public:         r.Public,
		})
	}

	// ── Workflow Stats (scoped to tenant) ────────────────────────────────────
	db.Model(&models.DocumentWorkflow{}).Where("tenant_id = ?", tenantID).Count(&stats.WorkflowStats.Total)
	db.Model(&models.DocumentWorkflow{}).Where("tenant_id = ? AND status = ?", tenantID, "pending").Count(&stats.WorkflowStats.Pending)
	db.Model(&models.DocumentWorkflow{}).Where("tenant_id = ? AND status = ?", tenantID, "approved").Count(&stats.WorkflowStats.Approved)
	db.Model(&models.DocumentWorkflow{}).Where("tenant_id = ? AND status = ?", tenantID, "rejected").Count(&stats.WorkflowStats.Rejected)
	if stats.WorkflowStats.Total > 0 {
		stats.WorkflowStats.CompletionRate = float64(stats.WorkflowStats.Approved) / float64(stats.WorkflowStats.Total) * 100
	}

	// ── Signature Stats (scoped to tenant) ───────────────────────────────────
	db.Model(&models.SignatureRequest{}).Where("tenant_id = ?", tenantID).Count(&stats.SignatureStats.Total)
	db.Model(&models.SignatureRequest{}).Where("tenant_id = ? AND status = ?", tenantID, "pending").Count(&stats.SignatureStats.Pending)
	db.Model(&models.SignatureRequest{}).Where("tenant_id = ? AND status = ?", tenantID, "signed").Count(&stats.SignatureStats.Signed)
	db.Model(&models.SignatureRequest{}).Where("tenant_id = ? AND status = ?", tenantID, "declined").Count(&stats.SignatureStats.Declined)

	// ── Top Uploaders (top 10) ────────────────────────────────────────────────
	var uploaderRows []struct {
		OwnerID   string `gorm:"column:owner_id"`
		FullName  string `gorm:"column:full_name"`
		Email     string `gorm:"column:email"`
		Documents int64  `gorm:"column:documents"`
	}
	base.
		Joins("JOIN users ON users.id = documents.owner_id").
		Select("documents.owner_id::text, concat(users.first_name, ' ', users.last_name) as full_name, users.email, count(documents.id) as documents").
		Group("documents.owner_id, users.first_name, users.last_name, users.email").
		Order("documents DESC").
		Limit(10).
		Scan(&uploaderRows)
	for _, r := range uploaderRows {
		stats.TopUploaders = append(stats.TopUploaders, models.TopUploader{
			UserID:    r.OwnerID,
			FullName:  r.FullName,
			Email:     r.Email,
			Documents: r.Documents,
		})
	}

	return stats, nil
}

// GetDocumentList returns a filtered list of documents for CSV export.
func (s *AnalyticsService) GetDocumentList(db *gorm.DB, actor *models.User, filters *models.AnalyticsFilters) ([]models.Document, error) {
	query := db.Model(&models.Document{}).
		Preload("Owner").
		Preload("Department").
		Where("documents.status != ?", "deleted")
	query = scopeDocumentQuery(query, actor)

	if filters != nil {
		if filters.DepartmentID != nil {
			query = query.Where(
				"EXISTS (SELECT 1 FROM document_departments dd WHERE dd.document_id = documents.id AND dd.department_id = ? AND dd.deleted_at IS NULL)",
				*filters.DepartmentID,
			)
		}
		if filters.StartDate != nil {
			query = query.Where("documents.created_at >= ?", *filters.StartDate)
		}
		if filters.EndDate != nil {
			query = query.Where("documents.created_at <= ?", *filters.EndDate)
		}
		if filters.Limit > 0 {
			query = query.Limit(filters.Limit)
		}
		if filters.Offset > 0 {
			query = query.Offset(filters.Offset)
		}
	}

	var docs []models.Document
	if err := query.Order("documents.created_at DESC").Find(&docs).Error; err != nil {
		return nil, fmt.Errorf("failed to fetch documents: %w", err)
	}
	return docs, nil
}

// ===== Legacy Methods =====
