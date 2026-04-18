package models

import "time"

// ===== UNIDIMS Document Analytics Models =====

// TrendData is a monthly data point used across various trend charts.
type TrendData struct {
	Month string `json:"month"`
	Count int64  `json:"count"`
}

// DocCountByKey is a generic key → count breakdown (type, status, visibility).
type DocCountByKey struct {
	Key   string `json:"key"`
	Count int64  `json:"count"`
}

// DeptDocStats holds per-department document statistics.
type DeptDocStats struct {
	DepartmentID   string `json:"department_id"`
	DepartmentName string `json:"department_name"`
	TotalDocuments int64  `json:"total_documents"`
	Restricted     int64  `json:"restricted"`
	Public         int64  `json:"public"`
}

// WorkflowStats holds aggregated workflow status counts.
type WorkflowStats struct {
	Total          int64   `json:"total"`
	Pending        int64   `json:"pending"`
	Approved       int64   `json:"approved"`
	Rejected       int64   `json:"rejected"`
	CompletionRate float64 `json:"completion_rate"` // approved / total (%)
}

// SignatureStats holds aggregated signature request counts.
type SignatureStats struct {
	Total    int64 `json:"total"`
	Pending  int64 `json:"pending"`
	Signed   int64 `json:"signed"`
	Declined int64 `json:"declined"`
}

// TopUploader holds an uploader's aggregated document count.
type TopUploader struct {
	UserID    string `json:"user_id"`
	FullName  string `json:"full_name"`
	Email     string `json:"email"`
	Documents int64  `json:"documents"`
}

// DocDashboardStats is the main dashboard analytics response.
type DocDashboardStats struct {
	TotalDocuments int64           `json:"total_documents"`
	TotalActive    int64           `json:"total_active"`
	TotalArchived  int64           `json:"total_archived"`
	ByType         []DocCountByKey `json:"by_type"`
	ByStatus       []DocCountByKey `json:"by_status"`
	ByVisibility   []DocCountByKey `json:"by_visibility"`
	UploadTrend    []TrendData     `json:"upload_trend"` // last 6 months
	ByDepartment   []DeptDocStats  `json:"by_department"`
	WorkflowStats  WorkflowStats   `json:"workflow_stats"`
	TopUploaders   []TopUploader   `json:"top_uploaders"` // top 10
	SignatureStats SignatureStats  `json:"signature_stats"`
}

// AnalyticsFilters represents common query filter parameters.
type AnalyticsFilters struct {
	StartDate    *time.Time `json:"start_date"`
	EndDate      *time.Time `json:"end_date"`
	DepartmentID *string    `json:"department_id"`
	Granularity  string     `json:"granularity"` // day, week, month
	Limit        int        `json:"limit"`
	Offset       int        `json:"offset"`
}


