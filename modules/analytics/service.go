package analytics

import (
	"backend/global"
	"backend/models"
	"fmt"
	"time"

	"gorm.io/gorm"
)

// service is the unexported analytics service implementation.
// It receives App for infrastructure access (config, logger, email, upload).
// DB is passed as a method parameter (tenant-scoped by middleware).
type service struct {
	app *global.App
}

// Compile-time interface check
var _ Service = (*service)(nil)

// scopeDocumentQuery restricts to the actor's primary department when they are not a global user.
// Uses the document_departments join table (is_primary = true) as the canonical attribution.
func scopeDocumentQuery(query *gorm.DB, actor interface{}) *gorm.DB {
	// Type assert actor to *models.User
	user, ok := actor.(*models.User)
	if !ok {
		return query
	}

	// Super admins and admins have global access
	if user.RoleSlug == "super_admin" || user.RoleSlug == "admin" {
		return query
	}
	// Regular users are scoped to their primary department
	if user.DepartmentID != nil {
		return query.Where(
			"EXISTS (SELECT 1 FROM document_departments dd WHERE dd.document_id = documents.id AND dd.department_id = ? AND dd.is_primary = true AND dd.deleted_at IS NULL)",
			user.DepartmentID,
		)
	}
	return query
}

// GetDashboardStats returns aggregated document analytics.
// db is tenant-scoped from context; tenantID is extracted from the scoped DB.
func (s *service) GetDashboardStats(db *gorm.DB, tenantID string, actor interface{}) (*DashboardStatsDTO, error) {
	stats := &DashboardStatsDTO{}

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
		stats.ByType = append(stats.ByType, DocCountByKey{Key: r.DocumentType, Count: r.Count})
	}

	// ── By Status ─────────────────────────────────────────────────────────────
	var statusRows []struct {
		Status string `gorm:"column:status"`
		Count  int64  `gorm:"column:count"`
	}
	base.Select("status, count(*) as count").Group("status").Scan(&statusRows)
	for _, r := range statusRows {
		stats.ByStatus = append(stats.ByStatus, DocCountByKey{Key: r.Status, Count: r.Count})
	}

	// ── By Visibility ──────────────────────────────────────────────────────────
	var visRows []struct {
		VisibilityLevel string `gorm:"column:visibility_level"`
		Count           int64  `gorm:"column:count"`
	}
	base.Select("visibility_level, count(*) as count").Group("visibility_level").Scan(&visRows)
	for _, r := range visRows {
		stats.ByVisibility = append(stats.ByVisibility, DocCountByKey{Key: r.VisibilityLevel, Count: r.Count})
	}

	// ── Upload Trend (last 6 months) ──────────────────────────────────────────
	now := time.Now()
	stats.UploadTrend = []TrendData{}
	for i := 5; i >= 0; i-- {
		t := now.AddDate(0, -i, 0)
		monthStart := time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, t.Location())
		monthEnd := monthStart.AddDate(0, 1, 0)
		var count int64
		base.Where("created_at >= ? AND created_at < ?", monthStart, monthEnd).Count(&count)
		stats.UploadTrend = append(stats.UploadTrend, TrendData{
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
		stats.ByDepartment = append(stats.ByDepartment, DeptDocStats{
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
		stats.TopUploaders = append(stats.TopUploaders, TopUploader{
			UserID:    r.OwnerID,
			FullName:  r.FullName,
			Email:     r.Email,
			Documents: r.Documents,
		})
	}

	return stats, nil
}

// GetDocumentList returns filtered document list for export.
func (s *service) GetDocumentList(db *gorm.DB, actor interface{}, filters *AnalyticsFilters) ([]*DocumentListDTO, error) {
	base := db.Model(&models.Document{}).Where("status != ?", "deleted")
	base = scopeDocumentQuery(base, actor)

	// Apply date filters if provided
	if filters != nil {
		if filters.StartDate != nil {
			base = base.Where("created_at >= ?", *filters.StartDate)
		}
		if filters.EndDate != nil {
			base = base.Where("created_at <= ?", *filters.EndDate)
		}
		if filters.DepartmentID != nil {
			base = base.Joins("JOIN document_departments dd ON dd.document_id = documents.id").
				Where("dd.department_id = ? AND dd.is_primary = true AND dd.deleted_at IS NULL", *filters.DepartmentID)
		}
	}

	// Preload associations
	base = base.Preload("Owner").Preload("Department")

	// Apply pagination
	if filters != nil && filters.Limit > 0 {
		base = base.Limit(filters.Limit).Offset(filters.Offset)
	}

	var docs []*models.Document
	if err := base.Find(&docs).Error; err != nil {
		return nil, err
	}

	// Convert to DTOs
	result := make([]*DocumentListDTO, 0, len(docs))
	for _, doc := range docs {
		deptName := ""
		if doc.Department != nil {
			deptName = doc.Department.Name
		}
		uploaderName := ""
		uploaderEmail := ""
		if doc.Owner != nil {
			uploaderName = fmt.Sprintf("%s %s", doc.Owner.FirstName, doc.Owner.LastName)
			uploaderEmail = doc.Owner.Email
		}
		result = append(result, &DocumentListDTO{
			ID:              doc.ID.String(),
			Title:           doc.Title,
			DocumentType:    doc.DocumentType,
			Category:        doc.Category,
			Status:          doc.Status,
			VisibilityLevel: doc.VisibilityLevel,
			DepartmentName:  deptName,
			OwnerFullName:   uploaderName,
			OwnerEmail:      uploaderEmail,
			FileSize:        doc.FileSize,
			CreatedAt:       doc.CreatedAt,
		})
	}

	return result, nil
}
