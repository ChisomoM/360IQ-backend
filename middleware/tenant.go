package middleware

import (
	"backend/db"
	"backend/models"
	"strings"

	"github.com/labstack/echo/v4"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// TenantMiddleware extracts tenant ID from request and sets DB connection
func TenantMiddleware(logger *zap.SugaredLogger) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			path := c.Request().URL.Path

			// Skip health and diagnostic endpoints
			if path == "/api/v1/health" {
				return next(c)
			}

			// Skip auth routes — users don't have a tenant_id during authentication
			// Auth endpoints must query users globally, not scoped to a tenant
			if strings.HasPrefix(path, "/api/v1/auth") {
				// Set unscoped DB for user queries during authentication (no tenant filtering)
				unscopedDB := db.GetDB().Session(&gorm.Session{NewDB: true})
				c.Set("db", unscopedDB)
				return next(c)
			}

			// Skip ControlHub routes — they handle their own context.
			// We check both prefixes because some reverse proxy setups strip /api/v1.
			if strings.HasPrefix(path, "/api/v1/controlhub") ||
				strings.HasPrefix(path, "/controlhub") {
				return next(c)
			}

			tenantID := extractTenantID(c)
			if tenantID == "" {
				logger.Warnf("No tenant ID provided in request")
				return echo.NewHTTPError(400, "Tenant ID required")
			}
			c.Set("tenantID", tenantID)

			// Verify tenant exists in database (simplified, no longer checks separate meta DB)
			var count int64
			if err := db.GetDB().Model(&models.Tenant{}).
				Where("id = ? OR name = ?", tenantID, tenantID).
				Count(&count).Error; err != nil || count == 0 {
				logger.Warnf("Tenant not found or inactive: %s", tenantID)
				return echo.NewHTTPError(404, "Tenant not found")
			}

			// Scope the shared DB connection to this tenant
		// Use NewDB: true to ensure each scoped DB gets a fresh session without accumulated conditions
		scopedDB := db.GetDB().Session(&gorm.Session{NewDB: true}).Where("tenant_id = ?", tenantID).Set("tenant_id", tenantID)
		c.Set("db", scopedDB)

		return next(c)
		}
	}
}

// extractTenantID extracts tenant ID from request header
// Returns empty string if no tenant ID is found
func extractTenantID(c echo.Context) string {
	// Try header (explicit, required)
	if tenantID := c.Request().Header.Get("X-Tenant-ID"); tenantID != "" {
		return tenantID
	}

	// No tenant ID found — return empty string
	return ""
}
