package middleware

import (
	"backend/db"
	"backend/models"
	"net/http"
	"strings"

	"github.com/labstack/echo/v4"
)

// OnboardingGate blocks access to main B2B platform functions for tenants that
// have not completed onboarding (must be in APPROVED or ACTIVE state).
func OnboardingGate() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			path := c.Request().URL.Path

			// Allow health checks, auth routes, onboarding routes, and ControlHub routes
			if path == "/api/v1/health" ||
				strings.HasPrefix(path, "/api/v1/auth") ||
				strings.HasPrefix(path, "/api/v1/onboarding") ||
				strings.HasPrefix(path, "/api/v1/controlhub") ||
				strings.HasPrefix(path, "/controlhub") {
				return next(c)
			}

			tenantID, _ := c.Get("tenant_id").(string)
			if tenantID == "" {
				return next(c) // Let auth middleware handle empty token cases
			}

			var req models.OnboardingRequest
			err := db.GetDB().Where("tenant_id = ?", tenantID).First(&req).Error
			if err != nil {
				// No onboarding record exists yet - block with 403
				return c.JSON(http.StatusForbidden, map[string]interface{}{
					"status":  1,
					"message": "Onboarding profile required",
					"state":   "REGISTERED",
				})
			}

			// Only APPROVED and ACTIVE requests can bypass the gate
			if req.State != "APPROVED" && req.State != "ACTIVE" {
				return c.JSON(http.StatusForbidden, map[string]interface{}{
					"status":  1,
					"message": "Access restricted. Onboarding state: " + req.State,
					"state":   req.State,
				})
			}

			return next(c)
		}
	}
}
