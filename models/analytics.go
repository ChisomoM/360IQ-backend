package models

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
