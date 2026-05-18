package analytics

import (
	"backend/global"

	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

// Service defines analytics business logic operations.
type Service interface {
	// GetDashboardStats returns aggregated document analytics.
	GetDashboardStats(db *gorm.DB, tenantID string, actor interface{}) (*DashboardStatsDTO, error)

	// GetDocumentList returns filtered document list for export.
	GetDocumentList(db *gorm.DB, actor interface{}, filters *AnalyticsFilters) ([]*DocumentListDTO, error)
}

// Handler defines HTTP handlers for analytics endpoints.
type Handler interface {
	// GetDashboardStats handles GET /api/v1/analytics/dashboard
	GetDashboardStats(c echo.Context) error

	// ExportDocumentsCSV handles GET /api/v1/analytics/export/csv
	ExportDocumentsCSV(c echo.Context) error

	// ExportAnalyticsPDF handles GET /api/v1/analytics/export/pdf
	ExportAnalyticsPDF(c echo.Context) error
}

// NewService creates a new analytics service.
// The service receives App for access to infrastructure (config, logger, email, upload).
func NewService(app *global.App) Service {
	return &service{app: app}
}

// NewHandler creates a new analytics handler.
func NewHandler(svc Service) Handler {
	return &handler{service: svc}
}
