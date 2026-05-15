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

			// Fetch user with overrides and department assignments. tenantDB is the
			// middleware-scoped *gorm.DB carrying WHERE tenant_id = ?, which is
			// exactly the scope we want — a user ID is only unique within a tenant,
			// so dropping that scope (the previous NewDB:true) was an escape that
			// could resolve a foreign-tenant user with a colliding UUID.
			var user models.User
			err = tenantDB.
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

			// Fetch role by slug. tenantDB already carries WHERE tenant_id = ?,
			// so role lookup is automatically tenant-scoped.
			var role models.Role
			err = tenantDB.
				Preload("Permissions").
				Where("slug = ? AND is_system = ?", user.RoleSlug, true).
				First(&role).Error
			if err != nil {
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

			// User IDs are only unique within a tenant, so we keep the tenantDB
			// scope (WHERE tenant_id = ?) here. The previous NewDB:true would have
			// resolved a UUID-colliding super_admin from another tenant.
			var user models.User
			err = tenantDB.Select("role_slug").First(&user, userID).Error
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
