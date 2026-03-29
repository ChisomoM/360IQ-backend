package middleware

import (
	"backend/db"
	"strings"

	"github.com/labstack/echo/v4"
	"go.uber.org/zap"
)

// TenantMiddleware extracts tenant ID from request and sets DB connection
func TenantMiddleware(logger *zap.SugaredLogger) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			// Skip ControlHub routes — they handle their own context
			if strings.HasPrefix(c.Request().URL.Path, "/api/v1/controlhub") {
				return next(c)
			}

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

// extractTenantID extracts tenant ID from request with priority: header > JWT > subdomain > fallback
func extractTenantID(c echo.Context) string {
	// 1. Try header first (explicit, highest priority)
	if tenantID := c.Request().Header.Get("X-Tenant-ID"); tenantID != "" {
		return tenantID
	}

	// 2. Try JWT claim (from authenticated request)
	// Note: JWTMiddleware has not run yet when TenantMiddleware runs in global middleware
	// So we need to manually parse JWT here or this won't work
	// For now, we'll keep this as a placeholder; JWT extraction happens in JWTMiddleware
	// If needed, we can parse JWT manually before this check
	if jwtTenantID, ok := c.Get("jwt_tenant_id").(string); ok && jwtTenantID != "" {
		return jwtTenantID
	}

	// 3. Try subdomain  (e.g., avec.dims.local -> avec)
	host := c.Request().Host
	if parts := strings.Split(host, "."); len(parts) > 1 {
		subdomain := parts[0]
		// Exclude common non-tenant subdomains and controlhub
		if subdomain != "www" && subdomain != "api" && subdomain != "localhost" && subdomain != "controlhub" {
			// In a real app with subdomains, "avec" might map to the tenant DB name
			// For now, assume subdomain matches DB name
			return subdomain + "_meta" // or subdomain if DB name matches
		}
	}

	// 4. Fallback for Local Development
	// In production, this should return empty or error
	return "dims_meta"
}
