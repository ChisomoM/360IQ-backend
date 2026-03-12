package models

import "time"

// ===== Legacy Analytics Models (Union/Member focused) =====

type DemographicStats struct {
	GenderSplit map[string]int64 `json:"gender_split"`
	AgeGroups   map[string]int64 `json:"age_groups"` // e.g., "18-25", "26-35", etc.
}

type ProfessionalStats struct {
	SalaryScales map[string]int64 `json:"salary_scales"`
}

type JoinedReasonStats struct {
	Reasons map[string]int64 `json:"reasons"`
}

type TrendData struct {
	Month string `json:"month"`
	Count int64  `json:"count"`
}

type DashboardStats struct {
	TotalUsers    int64             `json:"total_users"`
	StatusCounts  map[string]int64  `json:"status_counts"`
	Demographics  DemographicStats  `json:"demographics"`
	Professionals ProfessionalStats `json:"professionals"`
	Trends        []TrendData       `json:"trends"`
	Reasons       map[string]int64  `json:"reasons"`
}

type DistrictStats struct {
	District            string `json:"district"`
	TotalMembers        int64  `json:"total_members"`
	ActiveMembers       int64  `json:"active_members"`
	PendingApplications int64  `json:"pending_applications"`
}

type RegionalAnalytics struct {
	Districts []DistrictStats `json:"districts"`
}

// ===== New Analytics Models (UNIDIS Student/Application Analytics) =====

// StudentStatusBreakdown represents enrollment status distribution
type StudentStatusBreakdown struct {
	StatusCounts []StatusCount `json:"status_counts"`
	Total        int64         `json:"total"`
}

type StatusCount struct {
	Status     string  `json:"status"`
	Count      int64   `json:"count"`
	Percentage float64 `json:"percentage"`
}

// EnrollmentTrendData represents time-series enrollment metrics
type EnrollmentTrendData struct {
	Series  []EnrollmentDataPoint `json:"series"`
	Summary EnrollmentSummary     `json:"summary"`
}

type EnrollmentDataPoint struct {
	Period      string    `json:"period"`      // e.g., "2025-01" for month
	Count       int64     `json:"count"`       // enrollments in this period
	ChangePct   float64   `json:"change_pct"`  // % change from previous period
	Cumulative  int64     `json:"cumulative"`  // running total
	Timestamp   time.Time `json:"timestamp"`   // period start date
}

type EnrollmentSummary struct {
	Total            int64   `json:"total"`
	AveragePerPeriod float64 `json:"average_per_period"`
	PeriodCount      int     `json:"period_count"`
	GrowthRate       float64 `json:"growth_rate"` // overall growth %
}

// ApplicationVolumeMetrics represents application submission analytics
type ApplicationVolumeMetrics struct {
	Series         []ApplicationDataPoint `json:"series"`
	StatusSummary  map[string]int64       `json:"status_summary"`
	Total          int64                  `json:"total"`
}

type ApplicationDataPoint struct {
	Period        string           `json:"period"`
	StatusCounts  map[string]int64 `json:"status_counts"` // pending, approved, rejected, under_review
	Total         int64            `json:"total"`
	Timestamp     time.Time        `json:"timestamp"`
}

// ApprovalRateReport represents approval statistics
type ApprovalRateReport struct {
	Overall       ApprovalRateData            `json:"overall"`
	ByProgram     []ProgramApprovalRate       `json:"by_program"`
	ByReviewer    []ReviewerApprovalRate      `json:"by_reviewer"`
	TimePeriod    string                      `json:"time_period"`
}

type ApprovalRateData struct {
	TotalReviewed   int64   `json:"total_reviewed"`
	Approved        int64   `json:"approved"`
	Rejected        int64   `json:"rejected"`
	ApprovalRate    float64 `json:"approval_rate"`    // percentage
	RejectionRate   float64 `json:"rejection_rate"`   // percentage
}

type ProgramApprovalRate struct {
	Programme        string  `json:"programme"`
	TotalApplications int64   `json:"total_applications"`
	Approved         int64   `json:"approved"`
	Rejected         int64   `json:"rejected"`
	ApprovalRate     float64 `json:"approval_rate"`
}

type ReviewerApprovalRate struct {
	ReviewerID       string  `json:"reviewer_id"`
	ReviewerName     string  `json:"reviewer_name"`
	TotalReviewed    int64   `json:"total_reviewed"`
	Approved         int64   `json:"approved"`
	Rejected         int64   `json:"rejected"`
	ApprovalRate     float64 `json:"approval_rate"`
	AvgProcessingDays float64 `json:"avg_processing_days"`
}

// ProgramPopularityData represents program demand metrics
type ProgramPopularityData struct {
	Programs []ProgramMetrics `json:"programs"`
	Total    int64            `json:"total_applications"`
}

type ProgramMetrics struct {
	Programme         string  `json:"programme"`
	DepartmentID      string  `json:"department_id"`
	DepartmentName    string  `json:"department_name"`
	TotalApplications int64   `json:"total_applications"`
	Approved          int64   `json:"approved"`
	Enrolled          int64   `json:"enrolled"`
	ConversionRate    float64 `json:"conversion_rate"` // enrolled / total
	Rank              int     `json:"rank"`
}

// ApplicationFunnelData represents stage progression tracking
type ApplicationFunnelData struct {
	Stages       []FunnelStage `json:"stages"`
	TotalStarted int64         `json:"total_started"`
	TotalEnrolled int64        `json:"total_enrolled"`
	OverallConversion float64  `json:"overall_conversion"`
}

type FunnelStage struct {
	Stage          string  `json:"stage"`
	Count          int64   `json:"count"`
	Percentage     float64 `json:"percentage"`      // % of total started
	DropOffCount   int64   `json:"drop_off_count"`  // count lost from previous stage
	DropOffPct     float64 `json:"drop_off_pct"`    // % lost from previous stage
	ConversionPct  float64 `json:"conversion_pct"`  // % converted to next stage
}

// AnalyticsFilters represents common filter parameters
type AnalyticsFilters struct {
	StartDate    *time.Time `json:"start_date"`
	EndDate      *time.Time `json:"end_date"`
	DepartmentID *string    `json:"department_id"`
	Programme    *string    `json:"programme"`
	Granularity  string     `json:"granularity"` // day, week, month
	Limit        int        `json:"limit"`
	Offset       int        `json:"offset"`
}

// AnalyticsMetadata provides context about the generated report
type AnalyticsMetadata struct {
	GeneratedAt    time.Time         `json:"generated_at"`
	FiltersApplied AnalyticsFilters  `json:"filters_applied"`
	RecordCount    int64             `json:"record_count"`
	UserScope      string            `json:"user_scope"` // global, department, district
}
