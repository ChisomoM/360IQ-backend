package handlers

import (
	"backend/models"
	"backend/pkg/response"
	"backend/services"
	"log"
	"net/http"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

type RBACHandler struct {
	rbacService *services.RBACService
	permService *services.PermissionService
}

func NewRBACHandler(rbacService *services.RBACService, permService *services.PermissionService) *RBACHandler {
	return &RBACHandler{
		rbacService: rbacService,
		permService: permService,
	}
}

// ListRoles returns all 3 system roles with permissions
// GET /api/v1/admin/roles
func (h *RBACHandler) ListRoles(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)

	roles, err := h.rbacService.ListRoles(tenantDB)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to fetch roles"))
	}

	return c.JSON(http.StatusOK, response.Success(roles))
}

// GetRoleBySlug fetches single role by slug with permissions
// GET /api/v1/admin/roles/:slug
func (h *RBACHandler) GetRoleBySlug(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)
	slug := c.Param("slug")

	role, err := h.rbacService.GetRoleBySlug(tenantDB, slug)
	if err != nil {
		return c.JSON(http.StatusNotFound, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.Success(role))
}

// UpdateRolePermissions updates permissions for admin/user roles
// PUT /api/v1/admin/roles/:slug/permissions
// Request body: { "permission_ids": ["uuid1", "uuid2", ...] }
func (h *RBACHandler) UpdateRolePermissions(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)
	slug := c.Param("slug")

	var req struct {
		PermissionIDs []uuid.UUID `json:"permission_ids"`
	}
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request payload"))
	}

	if err := h.rbacService.UpdateRolePermissions(tenantDB, slug, req.PermissionIDs); err != nil {
		if err.Error() == "system roles cannot be modified" {
			return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
		}
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to update role permissions"))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Role permissions updated successfully", nil))
}

// GrantPermissionToRole grants a specific permission to a role
// PUT /api/v1/admin/roles/:slug/permissions/:permissionId
func (h *RBACHandler) GrantPermissionToRole(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)
	slug := c.Param("slug")
	permissionIDStr := c.Param("permissionId")

	permissionID, err := uuid.Parse(permissionIDStr)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid permission ID"))
	}

	log.Printf("[Handler] GrantPermissionToRole: slug=%s, permissionID=%s", slug, permissionIDStr)
	if err := h.rbacService.GrantPermissionToRole(tenantDB, slug, permissionID); err != nil {
		log.Printf("[Handler] GrantPermissionToRole error: %v", err)
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	log.Printf("[Handler] GrantPermissionToRole SUCCESS")
	return c.JSON(http.StatusOK, response.SuccessWithMessage("Permission granted to role", nil))
}

// RevokePermissionFromRole revokes a specific permission from a role
// DELETE /api/v1/admin/roles/:slug/permissions/:permissionId
func (h *RBACHandler) RevokePermissionFromRole(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)
	slug := c.Param("slug")
	permissionIDStr := c.Param("permissionId")

	permissionID, err := uuid.Parse(permissionIDStr)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid permission ID"))
	}

	log.Printf("[Handler] RevokePermissionFromRole: slug=%s, permissionID=%s", slug, permissionIDStr)
	if err := h.rbacService.RevokePermissionFromRole(tenantDB, slug, permissionID); err != nil {
		log.Printf("[Handler] RevokePermissionFromRole error: %v", err)
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	log.Printf("[Handler] RevokePermissionFromRole SUCCESS")
	return c.JSON(http.StatusOK, response.SuccessWithMessage("Permission revoked from role", nil))
}

// ResolveUserPermissions returns final permission codes for user
// GET /api/v1/admin/users/:userId/permissions/resolved
func (h *RBACHandler) ResolveUserPermissions(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)
	tenantID, _ := c.Get("tenantID").(string)
	userIDStr := c.Param("userId")

	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid user ID"))
	}

	permissions, err := h.rbacService.ResolveUserPermissions(tenantDB, tenantID, userID)
	if err != nil {
		return c.JSON(http.StatusNotFound, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.Success(map[string]interface{}{
		"user_id":     userID,
		"permissions": permissions,
	}))
}

// GetMyPermissions returns the fully resolved permission codes for the currently
// authenticated user (role permissions + overrides applied).
// GET /api/v1/me/permissions
//
// Uses the same DB query pattern as RequirePermission middleware (which is proven
// to work) rather than going through RBACService.ResolveUserPermissions, which
// has a session-scoping edge case in GORM v1.31.x.
func (h *RBACHandler) GetMyPermissions(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)
	userIDStr, _ := c.Get("user_id").(string)

	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Invalid user ID"))
	}

	// Step 1: Fetch user with overrides. tenantDB carries WHERE tenant_id = ?,
	// which is correct — user IDs are unique only within a tenant.
	var user models.User
	if err := tenantDB.
		Preload("PermissionOverrides.Permission").
		First(&user, userID).Error; err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("User not found"))
	}

	// Step 2: Super admin bypass — return all permissions for THIS tenant
	// (super_admin is per-tenant; tenantDB scope keeps us inside the boundary).
	if user.RoleSlug == "super_admin" {
		var allPerms []models.Permission
		if err := tenantDB.Find(&allPerms).Error; err != nil {
			return c.JSON(http.StatusInternalServerError, response.Error("Failed to fetch permissions"))
		}
		codes := make([]string, len(allPerms))
		for i, p := range allPerms {
			codes[i] = p.Code
		}
		return c.JSON(http.StatusOK, response.Success(codes))
	}

	// Step 3: Fetch role by slug. tenantDB already scopes by tenant_id.
	var role models.Role
	if err := tenantDB.
		Preload("Permissions").
		Where("slug = ? AND is_system = ?", user.RoleSlug, true).
		First(&role).Error; err != nil {
		// Role not found — return empty set so caller knows their state.
		log.Printf("[GetMyPermissions] role not found for slug=%q userID=%s: %v", user.RoleSlug, userID, err)
		return c.JSON(http.StatusOK, response.Success([]string{}))
	}

	// Step 4: Build permission map and apply overrides.
	permMap := make(map[string]bool)
	for _, p := range role.Permissions {
		permMap[p.Code] = true
	}
	for _, override := range user.PermissionOverrides {
		if override.Granted {
			permMap[override.Permission.Code] = true
		} else {
			delete(permMap, override.Permission.Code)
		}
	}

	codes := make([]string, 0, len(permMap))
	for code := range permMap {
		codes = append(codes, code)
	}
	return c.JSON(http.StatusOK, response.Success(codes))
}
