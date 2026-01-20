package handlers

import (
	"backend/models"
	"backend/pkg/response"
	"net/http"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

type AuditHandler struct{}

func NewAuditHandler() *AuditHandler {
	return &AuditHandler{}
}

// CreateLog handles explicit audit log creation from the client
// POST /api/v1/audit
func (h *AuditHandler) CreateLog(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	var log models.AuditLog
	if err := c.Bind(&log); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	// Set user ID from context if not provided
	if log.UserID == uuid.Nil {
		userIDStr, ok := c.Get("user_id").(string)
		if ok {
			log.UserID, _ = uuid.Parse(userIDStr)
		}
	}

	// Ensure IP and User Agent are captured if not provided
	if log.IPAddress == "" {
		log.IPAddress = c.RealIP()
	}
	if log.UserAgent == "" {
		log.UserAgent = c.Request().UserAgent()
	}

	if err := tenantDB.Create(&log).Error; err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to create audit log"))
	}

	return c.JSON(http.StatusCreated, response.SuccessWithMessage("Audit log created", nil))
}

// ListLogs returns a list of audit logs
// GET /api/v1/audit
func (h *AuditHandler) ListLogs(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	var logs []models.AuditLog
	query := tenantDB.Model(&models.AuditLog{}).Preload("User")

	// Filters
	if action := c.QueryParam("action"); action != "" {
		query = query.Where("action = ?", action)
	}
	if userID := c.QueryParam("user_id"); userID != "" {
		query = query.Where("user_id = ?", userID)
	}

	if err := query.Order("created_at desc").Limit(100).Find(&logs).Error; err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to fetch audit logs"))
	}

	return c.JSON(http.StatusOK, response.Success(logs))
}
