package audit

import (
	"backend/models"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Service handles audit business logic
type Service struct{}

// NewService creates a new audit service
func NewService() *Service {
	return &Service{}
}

// CreateLogRequest represents the incoming request for creating an audit log
type CreateLogRequest struct {
	UserID     uuid.UUID              `json:"user_id"`
	Action     string                 `json:"action" binding:"required"`
	Resource   string                 `json:"resource" binding:"required"`
	ResourceID string                 `json:"resource_id"`
	Details    map[string]interface{} `json:"details"`
	IPAddress  string                 `json:"ip_address"`
	UserAgent  string                 `json:"user_agent"`
}

// CreateLog creates a new audit log entry
func (s *Service) CreateLog(db *gorm.DB, tenantID string, log CreateLogRequest, realIP string, userAgent string) error {
	// Set defaults if not provided
	if log.IPAddress == "" {
		log.IPAddress = realIP
	}
	if log.UserAgent == "" {
		log.UserAgent = userAgent
	}

	payload := map[string]interface{}{
		"id":          uuid.New(),
		"created_at":  time.Now(),
		"updated_at":  time.Now(),
		"tenant_id":   tenantID,
		"user_id":     log.UserID,
		"action":      log.Action,
		"resource":    log.Resource,
		"resource_id": log.ResourceID,
		"details":     log.Details,
		"ip_address":  log.IPAddress,
		"user_agent":  log.UserAgent,
	}

	if err := db.Table("audit_logs").Create(payload).Error; err != nil {
		return err
	}

	return nil
}

// ListLogsFilter represents filtering options for listing audit logs
type ListLogsFilter struct {
	Action string
	UserID string
}

// ListLogs retrieves audit logs with optional filters
func (s *Service) ListLogs(db *gorm.DB, filter ListLogsFilter) ([]models.AuditLog, error) {
	var logs []models.AuditLog
	query := db.Model(&models.AuditLog{}).Preload("User")

	if filter.Action != "" {
		query = query.Where("action = ?", filter.Action)
	}
	if filter.UserID != "" {
		query = query.Where("user_id = ?", filter.UserID)
	}

	if err := query.Order("created_at desc").Limit(100).Find(&logs).Error; err != nil {
		return nil, err
	}

	return logs, nil
}
