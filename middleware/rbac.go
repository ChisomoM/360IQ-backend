package middleware

import (
	"backend/models"
	"backend/pkg/response"
	"net/http"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

// RequirePermission checks if the user has a specific permission
func RequirePermission(code string) echo.MiddlewareFunc {
	return RequireAnyPermission(code)
}

// RequireAnyPermission checks if the user has at least one of the given permissions
func RequireAnyPermission(codes ...string) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			tenantDB, ok := c.Get("db").(*gorm.DB)
			if !ok {
				return c.JSON(http.StatusInternalServerError, response.Error("Missing DB context"))
			}

			userIDStr, ok := c.Get("user_id").(string)
			if !ok {
				return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
			}
			userID, err := uuid.Parse(userIDStr)
			if err != nil {
				return c.JSON(http.StatusUnauthorized, response.Error("Invalid user ID format"))
			}

			var user models.User
			err = tenantDB.Preload("Role.Permissions").First(&user, userID).Error
			if err != nil {
				return c.JSON(http.StatusUnauthorized, response.Error("User record not found"))
			}

			allowed := make(map[string]bool, len(codes))
			for _, code := range codes {
				allowed[code] = true
			}

			hasPerm := false
			for _, p := range user.Role.Permissions {
				if allowed[p.Code] {
					hasPerm = true
					break
				}
			}

			if !hasPerm {
				return c.JSON(http.StatusForbidden, response.Error("Forbidden: Insufficient permissions"))
			}

			c.Set("user", &user)
			return next(c)
		}
	}
}

// GlobalOnly ensures the user has a global level role
func GlobalOnly() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			level, ok := c.Get("level").(string)
			if !ok || level != "global" {
				return c.JSON(http.StatusForbidden, response.Error("Forbidden: Global access required"))
			}
			return next(c)
		}
	}
}
