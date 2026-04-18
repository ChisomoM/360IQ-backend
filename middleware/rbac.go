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
// Now supports: super_admin bypass, permission overrides, and role-based permissions
func RequirePermission(code string) echo.MiddlewareFunc {
	return RequireAnyPermission(code)
}

// RequireAnyPermission checks if the user has at least one of the given permissions
// Integrates with RBAC redesign: super_admin bypass + permission overrides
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

			// Fetch user with overrides, and department assignments
			// IMPORTANT: Use a fresh session (NewDB: true) to prevent preloads from polluting the shared DB instance.
			var user models.User
			err = tenantDB.Session(&gorm.Session{NewDB: true}).
				Preload("PermissionOverrides.Permission").
				Preload("Departments").
				First(&user, userID).Error
			if err != nil {
				return c.JSON(http.StatusUnauthorized, response.Error("User record not found"))
			}

			// Super admin bypass - always allowed
			if user.RoleSlug == "super_admin" {
				c.Set("user", &user)
				return next(c)
			}

			// Fetch role by slug to get permissions
			var role models.Role
			err = tenantDB.Session(&gorm.Session{NewDB: true}).
				Preload("Permissions").
				Where("slug = ? AND is_system = ?", user.RoleSlug, true).
				First(&role).Error
			if err != nil {
				// Role not found - deny access
				return c.JSON(http.StatusForbidden, response.Error("Forbidden: Role not found"))
			}

			// Build permission map from role
			permMap := make(map[string]bool)
			for _, p := range role.Permissions {
				permMap[p.Code] = true
			}

			// Apply permission overrides
			for _, override := range user.PermissionOverrides {
				if override.Granted {
					permMap[override.Permission.Code] = true // Grant
				} else {
					delete(permMap, override.Permission.Code) // Deny
				}
			}

			// Check if user has any of the required permissions
			hasPerm := false
			for _, code := range codes {
				if permMap[code] {
					hasPerm = true
					break
				}
			}

			if !hasPerm {
				return c.JSON(http.StatusForbidden, response.Error("Forbidden: Insufficient permissions"))
			}

			// Attach the loaded role (with Permissions) to user so downstream
			// scoping functions can use it without re-querying the DB.
			user.Role = &role
			c.Set("user", &user)
			return next(c)
		}
	}
}

// RequireSuperAdmin ensures user has super_admin role
func RequireSuperAdmin() echo.MiddlewareFunc {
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
			err = tenantDB.Session(&gorm.Session{NewDB: true}).Select("role_slug").First(&user, userID).Error
			if err != nil {
				return c.JSON(http.StatusUnauthorized, response.Error("User record not found"))
			}

			if user.RoleSlug != "super_admin" {
				return c.JSON(http.StatusForbidden, response.Error("Forbidden: Super admin access required"))
			}

			return next(c)
		}
	}
}
