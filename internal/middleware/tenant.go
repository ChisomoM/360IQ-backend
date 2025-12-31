package middleware

import (
	"backend/internal/db"
	"strings"

	"github.com/labstack/echo/v4"
	"go.uber.org/zap"
)

// TenantMiddleware extracts tenant ID from request and sets DB connection
func TenantMiddleware(logger *zap.SugaredLogger) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			tenantID := extractTenantID(c)
			c.Set("tenantID", tenantID)

			// Set DB connection based on tenant
			if tenantDB := db.GetTenantDB(tenantID); tenantDB != nil {
				c.Set("db", tenantDB)
			} else {
				logger.Warnf("No DB found for tenant: %s", tenantID)
				return echo.NewHTTPError(404, "Tenant not found")
			}

			return next(c)
		}
	}
}

// extractTenantID extracts tenant ID from header or subdomain
func extractTenantID(c echo.Context) string {
	// 1. Try header first
	if tenantID := c.Request().Header.Get("X-Tenant-ID"); tenantID != "" {
		return tenantID
	}

	// 2. Try subdomain (e.g., zute.unionnexus.zm -> zute)
	host := c.Request().Host
	if parts := strings.Split(host, "."); len(parts) > 1 {
		subdomain := parts[0]
		// Exclude common non-tenant subdomains
		if subdomain != "www" && subdomain != "api" && subdomain != "localhost" {
			// In a real app with subdomains, "zute" might map to "zute-tenant"
			// For now, we assume subdomain == tenant name or handle mapping
			return subdomain + "_tenant"
		}
	}

	// 3. Fallback for Local Development ONLY
	// In production, this should return empty or error
	return "zute-tenant"
}
