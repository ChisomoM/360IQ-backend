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

// scopeDocumentQuery restricts to the actor's department when they are not a global user.
func scopeDocumentQuery(query *gorm.DB, actor *models.User) *gorm.DB {
	if actor.Role.Level == "global" {
		return query
	}
	if actor.DepartmentID != nil {
		return query.Where("documents.department_id = ?", actor.DepartmentID)
	}
	return query
}

// GetDashboardStats returns aggregated document analytics.
func (s *AnalyticsService) GetDashboardStats(db *gorm.DB, actor *models.User) (*models.DocDashboardStats, error) {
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

	// ── By Department ─────────────────────────────────────────────────────────
	var deptRows []struct {
		DepartmentID   string `gorm:"column:department_id"`
		DepartmentName string `gorm:"column:department_name"`
		TotalDocuments int64  `gorm:"column:total_documents"`
		Restricted     int64  `gorm:"column:restricted"`
		Public         int64  `gorm:"column:public"`
	}
	db.Model(&models.Document{}).
		Where("documents.status != ?", "deleted").
		Joins("LEFT JOIN departments ON departments.id = documents.department_id").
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

	// ── Workflow Stats ────────────────────────────────────────────────────────
	db.Model(&models.DocumentWorkflow{}).Count(&stats.WorkflowStats.Total)
	db.Model(&models.DocumentWorkflow{}).Where("status = ?", "pending").Count(&stats.WorkflowStats.Pending)
	db.Model(&models.DocumentWorkflow{}).Where("status = ?", "approved").Count(&stats.WorkflowStats.Approved)
	db.Model(&models.DocumentWorkflow{}).Where("status = ?", "rejected").Count(&stats.WorkflowStats.Rejected)
	if stats.WorkflowStats.Total > 0 {
		stats.WorkflowStats.CompletionRate = float64(stats.WorkflowStats.Approved) / float64(stats.WorkflowStats.Total) * 100
	}

	// ── Signature Stats ───────────────────────────────────────────────────────
	db.Model(&models.SignatureRequest{}).Count(&stats.SignatureStats.Total)
	db.Model(&models.SignatureRequest{}).Where("status = ?", "pending").Count(&stats.SignatureStats.Pending)
	db.Model(&models.SignatureRequest{}).Where("status = ?", "signed").Count(&stats.SignatureStats.Signed)
	db.Model(&models.SignatureRequest{}).Where("status = ?", "declined").Count(&stats.SignatureStats.Declined)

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
			query = query.Where("documents.department_id = ?", *filters.DepartmentID)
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

// GetMembershipStats returns legacy membership-level analytics for regional governance dashboards.
func (s *AnalyticsService) GetMembershipStats(db *gorm.DB, actor *models.User) (*models.DashboardStats, error) {
	var stats models.DashboardStats
	stats.StatusCounts = make(map[string]int64)

	// Base User Query
	userQuery := db.Model(&models.User{})
	userQuery = ApplyRegionalFilter(userQuery, actor)

	// 1. Total & Status Counts
	userQuery.Count(&stats.TotalUsers)

	var activeCount, inactiveCount int64
	userQuery.Where("is_active = ?", true).Count(&activeCount)
	userQuery.Where("is_active = ?", false).Count(&inactiveCount)
	stats.StatusCounts["active"] = activeCount
	stats.StatusCounts["inactive"] = inactiveCount

	// 2. Demographics - Gender
	stats.Demographics.GenderSplit = make(map[string]int64)
	var genderResults []struct {
		Gender string
		Count  int64
	}
	userQuery.Select("gender, count(*) as count").Group("gender").Scan(&genderResults)
	for _, r := range genderResults {
		if r.Gender == "" {
			stats.Demographics.GenderSplit["Unknown"] = r.Count
		} else {
			stats.Demographics.GenderSplit[r.Gender] = r.Count
		}
	}

	// 3. Demographics - Age Groups
	stats.Demographics.AgeGroups = make(map[string]int64)
	// Simple buckets
	buckets := []struct {
		Label string
		Min   int
		Max   int
	}{
		{"18-25", 18, 25},
		{"26-35", 26, 35},
		{"36-45", 36, 45},
		{"46-55", 46, 55},
		{"56+", 56, 150},
	}

	now := time.Now()
	for _, b := range buckets {
		minDate := now.AddDate(-b.Max-1, 0, 0)
		maxDate := now.AddDate(-b.Min, 0, 0)
		var count int64
		userQuery.Where("date_of_birth > ? AND date_of_birth <= ?", minDate, maxDate).Count(&count)
		stats.Demographics.AgeGroups[b.Label] = count
	}

	// 4. Professionals - Salary Scale
	stats.Professionals.SalaryScales = make(map[string]int64)
	var salaryResults []struct {
		SalaryScale string
		Count       int64
	}
	userQuery.Select("salary_scale, count(*) as count").Group("salary_scale").Scan(&salaryResults)
	for _, r := range salaryResults {
		if r.SalaryScale != "" {
			stats.Professionals.SalaryScales[r.SalaryScale] = r.Count
		}
	}

	// 5. Reasons for Joining
	stats.Reasons = make(map[string]int64)
	var reasonResults []struct {
		ReasonForJoining string
		Count            int64
	}
	userQuery.Select("reason_for_joining, count(*) as count").Group("reason_for_joining").Limit(10).Scan(&reasonResults)
	for _, r := range reasonResults {
		if r.ReasonForJoining != "" {
			stats.Reasons[r.ReasonForJoining] = r.Count
		}
	}

	// 6. Trends - Last 6 Months MoM
	stats.Trends = []models.TrendData{}
	for i := 5; i >= 0; i-- {
		t := now.AddDate(0, -i, 0)
		monthStart := time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, t.Location())
		monthEnd := monthStart.AddDate(0, 1, 0)

		var count int64
		userQuery.Where("created_at >= ? AND created_at < ?", monthStart, monthEnd).Count(&count)
		stats.Trends = append(stats.Trends, models.TrendData{
			Month: t.Format("Jan 2006"),
			Count: count,
		})
	}

	return &stats, nil
}

// GetRegionalAnalytics returns member and application stats per district
func (s *AnalyticsService) GetRegionalAnalytics(db *gorm.DB, actor *models.User) ([]models.DistrictStats, error) {
	var results []models.DistrictStats

	// 1. Get User stats per district
	var userStats []struct {
		District      string
		TotalMembers  int64
		ActiveMembers int64
	}

	userQuery := db.Model(&models.User{})
	userQuery = ApplyRegionalFilter(userQuery, actor)

	err := userQuery.Select("district, count(*) as total_members, sum(case when is_active = true then 1 else 0 end) as active_members").
		Group("district").
		Scan(&userStats).Error
	if err != nil {
		return nil, err
	}

	// 2. Get Application stats per district
	var appStats []struct {
		District            string
		PendingApplications int64
	}

	appQuery := db.Model(&models.JoinApplication{}).Where("status = ?", "pending")
	appQuery = ApplyRegionalFilter(appQuery, actor)

	err = appQuery.Select("district, count(*) as pending_applications").
		Group("district").
		Scan(&appStats).Error
	if err != nil {
		return nil, err
	}

	// 3. Merge results
	statsMap := make(map[string]models.DistrictStats)

	for _, us := range userStats {
		if us.District == "" {
			continue
		}
		statsMap[us.District] = models.DistrictStats{
			District:      us.District,
			TotalMembers:  us.TotalMembers,
			ActiveMembers: us.ActiveMembers,
		}
	}

	for _, as := range appStats {
		if as.District == "" {
			continue
		}
		s, exists := statsMap[as.District]
		if !exists {
			s = models.DistrictStats{District: as.District}
		}
		s.PendingApplications = as.PendingApplications
		statsMap[as.District] = s
	}

	for _, s := range statsMap {
		results = append(results, s)
	}

	return results, nil
}

// ===== Legacy Methods =====
