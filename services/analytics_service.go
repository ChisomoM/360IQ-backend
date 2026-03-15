package services

import (
	"backend/models"
	"time"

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

// ===== Legacy Methods =====
