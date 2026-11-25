package middleware

import (
	"backend/db"
	"backend/models"
	"strings"

	"github.com/labstack/echo/v4"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// TenantMiddleware resolves the tenant from the validated JWT claims and attaches
// a WHERE-scoped *gorm.DB to the Echo context. It must run after JWTMiddleware
// so that "tenant_id" is already present in the context.
func TenantMiddleware(logger *zap.SugaredLogger) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			path := c.Request().URL.Path

			// Skip health and diagnostic endpoints
			if path == "/api/v1/health" {
				return next(c)
			}

			// Skip ControlHub routes — they handle their own context.
			// We check both prefixes because some reverse proxy setups strip /api/v1.
			if strings.HasPrefix(path, "/api/v1/controlhub") ||
				strings.HasPrefix(path, "/controlhub") {
				return next(c)
			}

			// tenant_id is set in context by JWTMiddleware after validating the token.
			tenantID, _ := c.Get("tenant_id").(string)
			if tenantID == "" {
				logger.Warnf("No tenant_id in JWT context for request: %s", path)
				return echo.NewHTTPError(401, "Authentication required")
			}

			c.Set("tenantID", tenantID)

			// Verify tenant exists in database. The default tenant uses a slug id
			// ("dims") while provisioned tenants use uuids, so compare id as text
			// and fall back to a case-insensitive name match.
			var count int64
			if err := db.GetDB().Model(&models.Tenant{}).
				Where("id::text = ? OR LOWER(name) = LOWER(?)", tenantID, tenantID).
				Count(&count).Error; err != nil || count == 0 {
				logger.Warnf("Tenant not found: %s", tenantID)
				return echo.NewHTTPError(404, "Tenant not found")
			}

			// Attach a WHERE-scoped session so every handler query is automatically
			// tenant-scoped without any per-query effort.
			// Session(NewDB:false) preserves the WHERE clause across preloads.
			scopedDB := db.GetDB().Where("tenant_id = ?", tenantID).Session(&gorm.Session{NewDB: false})
			c.Set("db", scopedDB)

			return next(c)
		}
	}
}
