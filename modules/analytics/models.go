package analytics

import "time"

// ===== Unexported Domain Models =====

// documentAnalytics represents internal document data used in aggregations.
type documentAnalytics struct {
	ID              string
	Title           string
	DocumentType    string
	Category        string
	Status          string
	VisibilityLevel string
	FileSize        int64
	CreatedAt       time.Time
	OwnerID         string
	OwnerFirstName  string
	OwnerLastName   string
	OwnerEmail      string
	DepartmentID    *string
	DepartmentName  string
}

// ===== Exported DTOs =====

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

// DashboardStatsDTO is the main dashboard analytics response.
// This DTO wraps the analytics response in the standard response format.
type DashboardStatsDTO struct {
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

// DocumentListDTO represents a document in export context.
type DocumentListDTO struct {
	ID              string    `json:"id"`
	Title           string    `json:"title"`
	DocumentType    string    `json:"document_type"`
	Category        string    `json:"category"`
	Status          string    `json:"status"`
	VisibilityLevel string    `json:"visibility_level"`
	DepartmentName  string    `json:"department_name"`
	OwnerFullName   string    `json:"owner_full_name"`
	OwnerEmail      string    `json:"owner_email"`
	FileSize        int64     `json:"file_size"`
	CreatedAt       time.Time `json:"created_at"`
}

// AnalyticsFilters represents common query filter parameters.
type AnalyticsFilters struct {
	StartDate    *time.Time
	EndDate      *time.Time
	DepartmentID *string
	Granularity  string // day, week, month
	Limit        int
	Offset       int
}
