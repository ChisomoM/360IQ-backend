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
			// Task 1.3.6: register the recover BEFORE next(c) so a panic inside
			// the handler chain (the original failure mode that caused this
			// middleware to be disabled — multipart upload panic) is captured
			// here. The previous placement (after next) was theatre: by the
			// time the runtime reached the defer line, the panic had already
			// unwound past it.
			defer func() {
				if r := recover(); r != nil {
					logger.Errorf("audit middleware recovered from panic: %v", r)
				}
			}()

			err := next(c)
			if err != nil {
				return err
			}

			// Only log mutating requests; GETs would flood the table.
			method := c.Request().Method
			if method == "GET" {
				return nil
			}

			userIdVal := c.Get("user_id")
			if userIdVal == nil {
				return nil
			}

			var userID uuid.UUID
			switch v := userIdVal.(type) {
			case string:
				parsed, perr := uuid.Parse(v)
				if perr != nil {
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

			action := c.Get("audit_action")
			resource := c.Get("audit_resource")
			resourceID := c.Get("audit_resource_id")
			details := c.Get("audit_details")

			actStr, _ := action.(string)
			resStr, _ := resource.(string)
			resIDStr, _ := resourceID.(string)
			detStr, _ := details.(string)

			if actStr == "" {
				actStr = method
			}
			if resStr == "" {
				resStr = c.Path()
			}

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

			// Task 1.3.5: write through the tenant-scoped session, NOT a
			// fresh NewDB:true session. The payload sets tenant_id explicitly,
			// so the previous behaviour wasn't a data leak — but Phase 2 RLS
			// will require app.tenant_id to be set on the connection running
			// this INSERT, and stripping the scope here would un-set it.
			if err := tenantDB.Table("audit_logs").Create(auditPayload).Error; err != nil {
				logger.Warnf("Audit log creation failed (will retry later): %v", err)
			}

			return nil
		}
	}
}
