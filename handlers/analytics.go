package handlers

import (
	"backend/models"
	"backend/pkg/response"
	"backend/services"
	"encoding/csv"
	"fmt"
	"net/http"
	"time"

	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

type AnalyticsHandler struct {
	analyticsService *services.AnalyticsService
}

func NewAnalyticsHandler(as *services.AnalyticsService) *AnalyticsHandler {
	return &AnalyticsHandler{
		analyticsService: as,
	}
}

// GetDashboardStats returns aggregated statistics
// GET /api/v1/analytics/dashboard
func (h *AnalyticsHandler) GetDashboardStats(c echo.Context) error {
	db, ok := c.Get("db").(*gorm.DB)
	if !ok {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	actor, ok := c.Get("user").(*models.User)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}

	stats, err := h.analyticsService.GetDashboardStats(db, actor)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.Success(stats))
}

// ExportUsersCSV exports users to CSV respecting scope
// GET /api/v1/analytics/export/users
func (h *AnalyticsHandler) ExportUsersCSV(c echo.Context) error {
	db, ok := c.Get("db").(*gorm.DB)
	if !ok {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	actor, ok := c.Get("user").(*models.User)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}

	// Fetch users scoped to actor
	var users []models.User
	query := db.Model(&models.User{}).Preload("Role")
	query = services.ApplyRegionalFilter(query, actor)

	if err := query.Find(&users).Error; err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to fetch users for export"))
	}

	// Set CSV headers
	c.Response().Header().Set(echo.HeaderContentType, "text/csv")
	c.Response().Header().Set(echo.HeaderContentDisposition, "attachment;filename=users_export.csv")
	c.Response().WriteHeader(http.StatusOK)

	csvWriter := csv.NewWriter(c.Response().Writer)
	defer csvWriter.Flush()

	// Write Header
	csvWriter.Write([]string{"ID", "Email", "First Name", "Last Name", "Gender", "District", "Province", "Salary Scale", "Joined At"})

	// Write Data
	for _, u := range users {
		csvWriter.Write([]string{
			fmt.Sprintf("%d", u.ID),
			u.Email,
			u.FirstName,
			u.LastName,
			u.Gender,
			u.District,
			u.Province,
			u.SalaryScale,
			u.CreatedAt.Format("2006-01-02"),
		})
	}

	return nil
}

// GetRegionalAnalytics returns stats per district
// GET /api/v1/analytics/regions
func (h *AnalyticsHandler) GetRegionalAnalytics(c echo.Context) error {
	db, ok := c.Get("db").(*gorm.DB)
	if !ok {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	actor, ok := c.Get("user").(*models.User)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}

	stats, err := h.analyticsService.GetRegionalAnalytics(db, actor)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.Success(stats))
}

// ===== New Analytics Handlers (UNIDIS) =====

// GetStudentStatusDistribution returns enrollment status breakdown
// GET /api/v1/analytics/students/status-distribution
func (h *AnalyticsHandler) GetStudentStatusDistribution(c echo.Context) error {
	db, ok := c.Get("db").(*gorm.DB)
	if !ok {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	actor, ok := c.Get("user").(*models.User)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}

	// Parse filters
	filters := &models.AnalyticsFilters{}
	if deptID := c.QueryParam("department_id"); deptID != "" {
		filters.DepartmentID = &deptID
	}

	result, err := h.analyticsService.GetStudentStatusDistribution(db, actor, filters)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.Success(result))
}

// GetEnrollmentTrends returns time-series enrollment data
// GET /api/v1/analytics/students/enrollment-trends
func (h *AnalyticsHandler) GetEnrollmentTrends(c echo.Context) error {
	db, ok := c.Get("db").(*gorm.DB)
	if !ok {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	actor, ok := c.Get("user").(*models.User)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}

	// Parse filters
	filters, err := parseAnalyticsFilters(c)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	result, err := h.analyticsService.GetEnrollmentTrends(db, actor, filters)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.Success(result))
}

// GetApplicationVolumeMetrics returns application submission analytics
// GET /api/v1/analytics/applications/volume-metrics
func (h *AnalyticsHandler) GetApplicationVolumeMetrics(c echo.Context) error {
	db, ok := c.Get("db").(*gorm.DB)
	if !ok {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	actor, ok := c.Get("user").(*models.User)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}

	filters, err := parseAnalyticsFilters(c)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	result, err := h.analyticsService.GetApplicationVolumeMetrics(db, actor, filters)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.Success(result))
}

// GetApprovalRates returns approval statistics
// GET /api/v1/analytics/applications/approval-rates
func (h *AnalyticsHandler) GetApprovalRates(c echo.Context) error {
	db, ok := c.Get("db").(*gorm.DB)
	if !ok {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	actor, ok := c.Get("user").(*models.User)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}

	filters, err := parseAnalyticsFilters(c)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	result, err := h.analyticsService.GetApprovalRateAnalysis(db, actor, filters)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.Success(result))
}

// GetProgramPopularity returns program demand metrics
// GET /api/v1/analytics/programs/popularity-ranking
func (h *AnalyticsHandler) GetProgramPopularity(c echo.Context) error {
	db, ok := c.Get("db").(*gorm.DB)
	if !ok {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	actor, ok := c.Get("user").(*models.User)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}

	filters, err := parseAnalyticsFilters(c)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	result, err := h.analyticsService.GetProgramPopularityRanking(db, actor, filters)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.Success(result))
}

// GetApplicationFunnel returns stage progression tracking
// GET /api/v1/analytics/applications/funnel
func (h *AnalyticsHandler) GetApplicationFunnel(c echo.Context) error {
	db, ok := c.Get("db").(*gorm.DB)
	if !ok {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	actor, ok := c.Get("user").(*models.User)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}

	filters, err := parseAnalyticsFilters(c)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	result, err := h.analyticsService.GetApplicationFunnel(db, actor, filters)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.Success(result))
}

// Helper function to parse common analytics filters from query params
func parseAnalyticsFilters(c echo.Context) (*models.AnalyticsFilters, error) {
	filters := &models.AnalyticsFilters{}

	// Parse date range
	if startDateStr := c.QueryParam("start_date"); startDateStr != "" {
		startDate, err := time.Parse("2006-01-02", startDateStr)
		if err != nil {
			return nil, fmt.Errorf("invalid start_date format, use YYYY-MM-DD")
		}
		filters.StartDate = &startDate
	}

	if endDateStr := c.QueryParam("end_date"); endDateStr != "" {
		endDate, err := time.Parse("2006-01-02", endDateStr)
		if err != nil {
			return nil, fmt.Errorf("invalid end_date format, use YYYY-MM-DD")
		}
		filters.EndDate = &endDate
	}

	// Parse department filter
	if deptID := c.QueryParam("department_id"); deptID != "" {
		filters.DepartmentID = &deptID
	}

	// Parse programme filter
	if programme := c.QueryParam("programme"); programme != "" {
		filters.Programme = &programme
	}

	// Parse granularity
	if granularity := c.QueryParam("granularity"); granularity != "" {
		if granularity != "day" && granularity != "week" && granularity != "month" {
			return nil, fmt.Errorf("invalid granularity, use day, week, or month")
		}
		filters.Granularity = granularity
	}

	// Parse limit and offset
	if limitStr := c.QueryParam("limit"); limitStr != "" {
		limit := 0
		fmt.Sscanf(limitStr, "%d", &limit)
		filters.Limit = limit
	}

	if offsetStr := c.QueryParam("offset"); offsetStr != "" {
		offset := 0
		fmt.Sscanf(offsetStr, "%d", &offset)
		filters.Offset = offset
	}

	return filters, nil
}
