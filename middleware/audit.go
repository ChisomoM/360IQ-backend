package middleware

import (
	"backend/models"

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

			auditLog := models.AuditLog{
				UserID:     userID,
				Action:     actStr,
				Resource:   resStr,
				ResourceID: resIDStr,
				Details:    detStr,
				IPAddress:  c.RealIP(),
				UserAgent:  c.Request().UserAgent(),
			}

			// Run in background to not block response?
			// For critical audit trails, synchronous might be safer, but async for perf.
			// Let's do synchronous for now to ensure consistency.
			if err := tenantDB.Create(&auditLog).Error; err != nil {
				logger.Errorf("Failed to create audit log: %v", err)
			}

			return nil
		}
	}
}
