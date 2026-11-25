package middleware

import (
	"backend/db"
	"backend/pkg/response"
	"net/http"

	"github.com/labstack/echo/v4"
)

// ControlHubOnly ensures the request is authenticated as a ControlHub super-admin
func ControlHubOnly() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			role, ok := c.Get("role").(string)
			if !ok || role != "controlhub" {
				return c.JSON(http.StatusForbidden, response.Error("ControlHub access required"))
			}

			// Verify level is 360iq_admin
			level, ok := c.Get("level").(string)
			if !ok || level != "360iq_admin" {
				return c.JSON(http.StatusForbidden, response.Error("360IQ admin access required"))
			}

			// Inject root DB for ControlHub endpoints since TenantMiddleware skips them
			c.Set("db", db.GetDB())

			return next(c)
		}
	}
}
