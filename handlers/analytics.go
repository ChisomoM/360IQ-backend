package handlers

import (
	"backend/models"
	"backend/pkg/response"
	"backend/services"
	"encoding/csv"
	"fmt"
	"net/http"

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
