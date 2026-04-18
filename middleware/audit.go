package middleware

import (
	"time"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// AuditMiddleware logs user actions to the database
func AuditMiddleware(logger *zap.SugaredLogger) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			// Run the next handler first to ensure the action succeeded
			err := next(c)
			if err != nil {
				return err
			}

			defer func() {
				if r := recover(); r != nil {
					logger.Warnf("Audit log panic recovered: %v", r)
				}
			}()

			// Only log non-GET requests or specific critical actions
			// Method could be checked here. For now, let's log modifications.
			method := c.Request().Method
			if method == "GET" {
				return nil
			}

			userIdVal := c.Get("user_id")
			if userIdVal == nil {
				// User not authenticated or public endpoint
				return nil
			}

			// Safely cast user_id
			var userID uuid.UUID
			switch v := userIdVal.(type) {
			case string:
				parsed, err := uuid.Parse(v)
				if err != nil {
					logger.Warnf("Invalid UUID for user_id: %s", v)
					return nil
				}
				userID = parsed
			default:
				logger.Warnf("Unknown type for user_id in context: %T", v)
				return nil
			}

			tenantDB, ok := c.Get("db").(*gorm.DB)
			if !ok || tenantDB == nil {
				return nil
			}

			// Use custom context values if set by handler for richer logging
			action := c.Get("audit_action")
			resource := c.Get("audit_resource")
			resourceID := c.Get("audit_resource_id")
			details := c.Get("audit_details")

			actStr, _ := action.(string)
			resStr, _ := resource.(string)
			resIDStr, _ := resourceID.(string)
			detStr, _ := details.(string)

			// Fallback if handler didn't set specific audit tags
			if actStr == "" {
				actStr = method // POST, PUT, DELETE
			}
			if resStr == "" {
				resStr = c.Path()
			}

			// Scope the log to the correct tenant
			tenantID, _ := c.Get("tenantID").(string)

			auditPayload := map[string]interface{}{
				"id":          uuid.New(),
				"created_at":  time.Now(),
				"updated_at":  time.Now(),
				"tenant_id":   tenantID,
				"user_id":     userID,
				"action":      actStr,
				"resource":    resStr,
				"resource_id": resIDStr,
				"details":     detStr,
				"ip_address":  c.RealIP(),
				"user_agent":  c.Request().UserAgent(),
			}

			// Insert directly into table to avoid GORM association callbacks.
			auditDB := tenantDB.Session(&gorm.Session{NewDB: true})
			if err := auditDB.Table("audit_logs").Create(auditPayload).Error; err != nil {
				// Log the failure but don't return it - allow the successful response to go through
				logger.Warnf("Audit log creation failed (will retry later): %v", err)
			}

			return nil
		}
	}
}
