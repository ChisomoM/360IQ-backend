package services

import (
	"backend/models"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type AnalyticsService struct {
}

func NewAnalyticsService() *AnalyticsService {
	return &AnalyticsService{}
}

func (s *AnalyticsService) GetDashboardStats(db *gorm.DB, actor *models.User) (*models.DashboardStats, error) {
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

// ===== New Analytics Methods (UNIDIS Student/Application Analytics) =====

// GetStudentStatusDistribution returns enrollment status breakdown
func (s *AnalyticsService) GetStudentStatusDistribution(db *gorm.DB, actor *models.User, filters *models.AnalyticsFilters) (*models.StudentStatusBreakdown, error) {
	query := db.Model(&models.Student{})

	// Apply department scoping
	query = ApplyDepartmentFilter(query, actor)

	// Apply filters
	if filters != nil && filters.DepartmentID != nil {
		query = query.Where("department_id = ?", *filters.DepartmentID)
	}

	// Get status counts
	var results []struct {
		Status string
		Count  int64
	}

	err := query.Select("enrollment_status as status, count(*) as count").
		Group("enrollment_status").
		Scan(&results).Error
	if err != nil {
		return nil, err
	}

	// Calculate total and percentages
	var total int64
	for _, r := range results {
		total += r.Count
	}

	statusCounts := make([]models.StatusCount, 0, len(results))
	for _, r := range results {
		percentage := float64(0)
		if total > 0 {
			percentage = float64(r.Count) / float64(total) * 100
		}
		statusCounts = append(statusCounts, models.StatusCount{
			Status:     r.Status,
			Count:      r.Count,
			Percentage: percentage,
		})
	}

	return &models.StudentStatusBreakdown{
		StatusCounts: statusCounts,
		Total:        total,
	}, nil
}

// GetEnrollmentTrends returns time-series enrollment data
func (s *AnalyticsService) GetEnrollmentTrends(db *gorm.DB, actor *models.User, filters *models.AnalyticsFilters) (*models.EnrollmentTrendData, error) {
	query := db.Model(&models.Student{})

	// Apply department scoping
	query = ApplyDepartmentFilter(query, actor)

	// Default date range if not provided (last 12 months)
	endDate := time.Now()
	startDate := endDate.AddDate(0, -12, 0)
	if filters != nil {
		if filters.EndDate != nil {
			endDate = *filters.EndDate
		}
		if filters.StartDate != nil {
			startDate = *filters.StartDate
		}
		if filters.DepartmentID != nil {
			query = query.Where("department_id = ?", *filters.DepartmentID)
		}
	}

	// Determine granularity
	granularity := "month"
	if filters != nil && filters.Granularity != "" {
		granularity = filters.Granularity
	}

	// Build date truncation expression based on granularity
	var dateTrunc string
	switch granularity {
	case "day":
		dateTrunc = "DATE_TRUNC('day', enrollment_date)"
	case "week":
		dateTrunc = "DATE_TRUNC('week', enrollment_date)"
	default:
		dateTrunc = "DATE_TRUNC('month', enrollment_date)"
	}

	// Get enrollment counts by period
	var results []struct {
		Period time.Time
		Count  int64
	}

	err := query.Select(fmt.Sprintf("%s as period, count(*) as count", dateTrunc)).
		Where("enrollment_date >= ? AND enrollment_date <= ?", startDate, endDate).
		Group("period").
		Order("period ASC").
		Scan(&results).Error
	if err != nil {
		return nil, err
	}

	// Build series with calculated metrics
	series := make([]models.EnrollmentDataPoint, len(results))
	var total int64
	var cumulative int64

	for i, r := range results {
		total += r.Count
		cumulative += r.Count

		// Calculate change percentage from previous period
		changePct := float64(0)
		if i > 0 && results[i-1].Count > 0 {
			changePct = float64(r.Count-results[i-1].Count) / float64(results[i-1].Count) * 100
		}

		periodStr := r.Period.Format("2006-01")
		if granularity == "day" {
			periodStr = r.Period.Format("2006-01-02")
		} else if granularity == "week" {
			periodStr = r.Period.Format("2006-W01")
		}

		series[i] = models.EnrollmentDataPoint{
			Period:     periodStr,
			Count:      r.Count,
			ChangePct:  changePct,
			Cumulative: cumulative,
			Timestamp:  r.Period,
		}
	}

	// Calculate summary
	avgPerPeriod := float64(0)
	growthRate := float64(0)
	if len(results) > 0 {
		avgPerPeriod = float64(total) / float64(len(results))
		if results[0].Count > 0 {
			growthRate = float64(results[len(results)-1].Count-results[0].Count) / float64(results[0].Count) * 100
		}
	}

	return &models.EnrollmentTrendData{
		Series: series,
		Summary: models.EnrollmentSummary{
			Total:            total,
			AveragePerPeriod: avgPerPeriod,
			PeriodCount:      len(results),
			GrowthRate:       growthRate,
		},
	}, nil
}

// GetApplicationVolumeMetrics returns application submission analytics
func (s *AnalyticsService) GetApplicationVolumeMetrics(db *gorm.DB, actor *models.User, filters *models.AnalyticsFilters) (*models.ApplicationVolumeMetrics, error) {
	query := db.Model(&models.Application{})

	// Apply department scoping
	query = ApplyDepartmentFilter(query, actor)

	// Default date range (last 6 months)
	endDate := time.Now()
	startDate := endDate.AddDate(0, -6, 0)
	if filters != nil {
		if filters.EndDate != nil {
			endDate = *filters.EndDate
		}
		if filters.StartDate != nil {
			startDate = *filters.StartDate
		}
		if filters.DepartmentID != nil {
			query = query.Where("department_id = ?", *filters.DepartmentID)
		}
		if filters.Programme != nil {
			query = query.Where("programme_of_study = ?", *filters.Programme)
		}
	}

	// Determine granularity
	granularity := "month"
	if filters != nil && filters.Granularity != "" {
		granularity = filters.Granularity
	}

	var dateTrunc string
	switch granularity {
	case "day":
		dateTrunc = "DATE_TRUNC('day', created_at)"
	case "week":
		dateTrunc = "DATE_TRUNC('week', created_at)"
	default:
		dateTrunc = "DATE_TRUNC('month', created_at)"
	}

	// Get application counts by period and status
	var results []struct {
		Period time.Time
		Status string
		Count  int64
	}

	err := query.Select(fmt.Sprintf("%s as period, status, count(*) as count", dateTrunc)).
		Where("created_at >= ? AND created_at <= ?", startDate, endDate).
		Group("period, status").
		Order("period ASC").
		Scan(&results).Error
	if err != nil {
		return nil, err
	}

	// Organize data by period
	periodMap := make(map[string]*models.ApplicationDataPoint)
	statusSummary := make(map[string]int64)

	for _, r := range results {
		periodStr := r.Period.Format("2006-01")
		if granularity == "day" {
			periodStr = r.Period.Format("2006-01-02")
		} else if granularity == "week" {
			periodStr = r.Period.Format("2006-W01")
		}

		if _, exists := periodMap[periodStr]; !exists {
			periodMap[periodStr] = &models.ApplicationDataPoint{
				Period:       periodStr,
				StatusCounts: make(map[string]int64),
				Timestamp:    r.Period,
			}
		}

		periodMap[periodStr].StatusCounts[r.Status] = r.Count
		periodMap[periodStr].Total += r.Count
		statusSummary[r.Status] += r.Count
	}

	// Convert map to sorted slice
	series := make([]models.ApplicationDataPoint, 0, len(periodMap))
	for _, point := range periodMap {
		series = append(series, *point)
	}

	// Calculate total
	var total int64
	for _, count := range statusSummary {
		total += count
	}

	return &models.ApplicationVolumeMetrics{
		Series:        series,
		StatusSummary: statusSummary,
		Total:         total,
	}, nil
}

// GetApprovalRateAnalysis returns approval statistics
func (s *AnalyticsService) GetApprovalRateAnalysis(db *gorm.DB, actor *models.User, filters *models.AnalyticsFilters) (*models.ApprovalRateReport, error) {
	query := db.Model(&models.Application{})

	// Apply department scoping
	query = ApplyDepartmentFilter(query, actor)

	// Apply filters
	if filters != nil {
		if filters.StartDate != nil && filters.EndDate != nil {
			query = query.Where("reviewed_at >= ? AND reviewed_at <= ?", *filters.StartDate, *filters.EndDate)
		}
		if filters.DepartmentID != nil {
			query = query.Where("department_id = ?", *filters.DepartmentID)
		}
		if filters.Programme != nil {
			query = query.Where("programme_of_study = ?", *filters.Programme)
		}
	}

	// Only include reviewed applications
	query = query.Where("status IN ?", []string{"approved", "rejected"})

	// Get overall approval rate
	var overallStats struct {
		TotalReviewed int64
		Approved      int64
		Rejected      int64
	}

	err := query.Select("count(*) as total_reviewed, sum(case when status = 'approved' then 1 else 0 end) as approved, sum(case when status = 'rejected' then 1 else 0 end) as rejected").
		Scan(&overallStats).Error
	if err != nil {
		return nil, err
	}

	approvalRate := float64(0)
	rejectionRate := float64(0)
	if overallStats.TotalReviewed > 0 {
		approvalRate = float64(overallStats.Approved) / float64(overallStats.TotalReviewed) * 100
		rejectionRate = float64(overallStats.Rejected) / float64(overallStats.TotalReviewed) * 100
	}

	overall := models.ApprovalRateData{
		TotalReviewed: overallStats.TotalReviewed,
		Approved:      overallStats.Approved,
		Rejected:      overallStats.Rejected,
		ApprovalRate:  approvalRate,
		RejectionRate: rejectionRate,
	}

	// Get approval rates by program
	var programResults []struct {
		Programme         string
		TotalApplications int64
		Approved          int64
		Rejected          int64
	}

	programQuery := db.Model(&models.Application{})
	programQuery = ApplyDepartmentFilter(programQuery, actor)
	if filters != nil {
		if filters.StartDate != nil && filters.EndDate != nil {
			programQuery = programQuery.Where("reviewed_at >= ? AND reviewed_at <= ?", *filters.StartDate, *filters.EndDate)
		}
		if filters.DepartmentID != nil {
			programQuery = programQuery.Where("department_id = ?", *filters.DepartmentID)
		}
	}

	err = programQuery.Select("programme_of_study as programme, count(*) as total_applications, sum(case when status = 'approved' then 1 else 0 end) as approved, sum(case when status = 'rejected' then 1 else 0 end) as rejected").
		Where("status IN ?", []string{"approved", "rejected"}).
		Group("programme_of_study").
		Scan(&programResults).Error
	if err != nil {
		return nil, err
	}

	byProgram := make([]models.ProgramApprovalRate, len(programResults))
	for i, pr := range programResults {
		rate := float64(0)
		if pr.TotalApplications > 0 {
			rate = float64(pr.Approved) / float64(pr.TotalApplications) * 100
		}
		byProgram[i] = models.ProgramApprovalRate{
			Programme:         pr.Programme,
			TotalApplications: pr.TotalApplications,
			Approved:          pr.Approved,
			Rejected:          pr.Rejected,
			ApprovalRate:      rate,
		}
	}

	// Get approval rates by reviewer
	var reviewerResults []struct {
		ReviewerID        uuid.UUID
		ReviewerFirstName string
		ReviewerLastName  string
		TotalReviewed     int64
		Approved          int64
		Rejected          int64
		AvgProcessingDays float64
	}

	reviewerQuery := db.Table("applications").
		Select(`applications.reviewed_by as reviewer_id, 
				users.first_name as reviewer_first_name, 
				users.last_name as reviewer_last_name,
				count(*) as total_reviewed,
				sum(case when applications.status = 'approved' then 1 else 0 end) as approved,
				sum(case when applications.status = 'rejected' then 1 else 0 end) as rejected,
				avg(EXTRACT(epoch FROM (applications.reviewed_at - applications.created_at))/86400) as avg_processing_days`).
		Joins("LEFT JOIN users ON applications.reviewed_by = users.id").
		Where("applications.status IN ?", []string{"approved", "rejected"}).
		Where("applications.reviewed_by IS NOT NULL")

	if filters != nil {
		if filters.StartDate != nil && filters.EndDate != nil {
			reviewerQuery = reviewerQuery.Where("applications.reviewed_at >= ? AND applications.reviewed_at <= ?", *filters.StartDate, *filters.EndDate)
		}
	}

	err = reviewerQuery.Group("applications.reviewed_by, users.first_name, users.last_name").
		Scan(&reviewerResults).Error
	if err != nil {
		return nil, err
	}

	byReviewer := make([]models.ReviewerApprovalRate, len(reviewerResults))
	for i, rr := range reviewerResults {
		rate := float64(0)
		if rr.TotalReviewed > 0 {
			rate = float64(rr.Approved) / float64(rr.TotalReviewed) * 100
		}
		byReviewer[i] = models.ReviewerApprovalRate{
			ReviewerID:        rr.ReviewerID.String(),
			ReviewerName:      fmt.Sprintf("%s %s", rr.ReviewerFirstName, rr.ReviewerLastName),
			TotalReviewed:     rr.TotalReviewed,
			Approved:          rr.Approved,
			Rejected:          rr.Rejected,
			ApprovalRate:      rate,
			AvgProcessingDays: rr.AvgProcessingDays,
		}
	}

	timePeriod := "All Time"
	if filters != nil && filters.StartDate != nil && filters.EndDate != nil {
		timePeriod = fmt.Sprintf("%s to %s", filters.StartDate.Format("2006-01-02"), filters.EndDate.Format("2006-01-02"))
	}

	return &models.ApprovalRateReport{
		Overall:    overall,
		ByProgram:  byProgram,
		ByReviewer: byReviewer,
		TimePeriod: timePeriod,
	}, nil
}

// GetProgramPopularityRanking returns program demand metrics
func (s *AnalyticsService) GetProgramPopularityRanking(db *gorm.DB, actor *models.User, filters *models.AnalyticsFilters) (*models.ProgramPopularityData, error) {
	query := db.Table("applications").
		Select(`applications.programme_of_study as programme,
				applications.department_id,
				departments.name as department_name,
				count(*) as total_applications,
				sum(case when applications.status = 'approved' then 1 else 0 end) as approved,
				count(students.id) as enrolled`).
		Joins("LEFT JOIN departments ON applications.department_id = departments.id").
		Joins("LEFT JOIN students ON applications.id = students.application_id")

	// Apply filters
	if filters != nil {
		if filters.StartDate != nil && filters.EndDate != nil {
			query = query.Where("applications.created_at >= ? AND applications.created_at <= ?", *filters.StartDate, *filters.EndDate)
		}
		if filters.DepartmentID != nil {
			query = query.Where("applications.department_id = ?", *filters.DepartmentID)
		}
	}

	var results []struct {
		Programme         string
		DepartmentID      uuid.UUID
		DepartmentName    string
		TotalApplications int64
		Approved          int64
		Enrolled          int64
	}

	err := query.Group("applications.programme_of_study, applications.department_id, departments.name").
		Order("total_applications DESC").
		Scan(&results).Error
	if err != nil {
		return nil, err
	}

	// Apply limit if specified
	limit := len(results)
	if filters != nil && filters.Limit > 0 && filters.Limit < limit {
		limit = filters.Limit
	}

	programs := make([]models.ProgramMetrics, 0, limit)
	var totalApplications int64

	for i := 0; i < limit && i < len(results); i++ {
		r := results[i]
		conversionRate := float64(0)
		if r.TotalApplications > 0 {
			conversionRate = float64(r.Enrolled) / float64(r.TotalApplications) * 100
		}

		programs = append(programs, models.ProgramMetrics{
			Programme:         r.Programme,
			DepartmentID:      r.DepartmentID.String(),
			DepartmentName:    r.DepartmentName,
			TotalApplications: r.TotalApplications,
			Approved:          r.Approved,
			Enrolled:          r.Enrolled,
			ConversionRate:    conversionRate,
			Rank:              i + 1,
		})

		totalApplications += r.TotalApplications
	}

	return &models.ProgramPopularityData{
		Programs: programs,
		Total:    totalApplications,
	}, nil
}

// GetApplicationFunnel returns stage progression tracking
func (s *AnalyticsService) GetApplicationFunnel(db *gorm.DB, actor *models.User, filters *models.AnalyticsFilters) (*models.ApplicationFunnelData, error) {
	query := db.Model(&models.Application{})

	// Apply department scoping
	query = ApplyDepartmentFilter(query, actor)

	// Apply filters
	if filters != nil {
		if filters.StartDate != nil && filters.EndDate != nil {
			query = query.Where("created_at >= ? AND created_at <= ?", *filters.StartDate, *filters.EndDate)
		}
		if filters.DepartmentID != nil {
			query = query.Where("department_id = ?", *filters.DepartmentID)
		}
		if filters.Programme != nil {
			query = query.Where("programme_of_study = ?", *filters.Programme)
		}
	}

	// Define funnel stages in order
	stageOrder := []string{"pending", "under_review", "approved", "enrolled"}
	stageCounts := make(map[string]int64)

	// Get count for each stage
	var totalSubmitted int64
	query.Count(&totalSubmitted)

	// Count by status
	var statusResults []struct {
		Status string
		Count  int64
	}
	query.Select("status, count(*) as count").Group("status").Scan(&statusResults)

	for _, sr := range statusResults {
		stageCounts[sr.Status] = sr.Count
	}

	// Count enrolled (need to join with students table)
	var enrolledCount int64
	db.Table("applications").
		Joins("INNER JOIN students ON applications.id = students.application_id").
		Where("applications.id IN (?)", query.Select("id")).
		Count(&enrolledCount)
	stageCounts["enrolled"] = enrolledCount

	// Build funnel stages with drop-off calculations
	stages := make([]models.FunnelStage, 0, len(stageOrder))
	var previousCount int64 = totalSubmitted

	for i, stage := range stageOrder {
		count := stageCounts[stage]

		// Calculate metrics
		percentage := float64(0)
		if totalSubmitted > 0 {
			percentage = float64(count) / float64(totalSubmitted) * 100
		}

		dropOffCount := int64(0)
		dropOffPct := float64(0)
		conversionPct := float64(0)

		if i > 0 {
			dropOffCount = previousCount - count
			if previousCount > 0 {
				dropOffPct = float64(dropOffCount) / float64(previousCount) * 100
				conversionPct = float64(count) / float64(previousCount) * 100
			}
		} else {
			// First stage, no drop-off
			conversionPct = 100
		}

		stages = append(stages, models.FunnelStage{
			Stage:         stage,
			Count:         count,
			Percentage:    percentage,
			DropOffCount:  dropOffCount,
			DropOffPct:    dropOffPct,
			ConversionPct: conversionPct,
		})

		previousCount = count
	}

	overallConversion := float64(0)
	if totalSubmitted > 0 {
		overallConversion = float64(enrolledCount) / float64(totalSubmitted) * 100
	}

	return &models.ApplicationFunnelData{
		Stages:            stages,
		TotalStarted:      totalSubmitted,
		TotalEnrolled:     enrolledCount,
		OverallConversion: overallConversion,
	}, nil
}

// ===== Legacy Methods =====
