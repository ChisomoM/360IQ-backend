package rbac

import (
	"backend/pkg/response"
	"net/http"

	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

// handler is the unexported RBAC HTTP handler implementation.
type handler struct {
	service Service
}

// Compile-time interface check
var _ Handler = (*handler)(nil)

// GetRoles handles GET /api/v1/admin/roles
func (h *handler) GetRoles(c echo.Context) error {
	db := c.Get("db").(*gorm.DB)

	roles, err := h.service.ListRoles(db)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.Success(roles))
}

// CreateRole handles POST /api/v1/admin/roles
func (h *handler) CreateRole(c echo.Context) error {
	db := c.Get("db").(*gorm.DB)

	var req CreateRoleRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	dto, err := h.service.CreateRole(db, &req)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	return c.JSON(http.StatusCreated, response.SuccessWithMessage("Role created", dto))
}

// UpdateRole handles PUT /api/v1/admin/roles/:slug
func (h *handler) UpdateRole(c echo.Context) error {
	db := c.Get("db").(*gorm.DB)
	slug := c.Param("slug")

	var req UpdateRoleRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	dto, err := h.service.UpdateRole(db, slug, &req)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Role updated", dto))
}

// DeleteRole handles DELETE /api/v1/admin/roles/:slug
func (h *handler) DeleteRole(c echo.Context) error {
	db := c.Get("db").(*gorm.DB)
	slug := c.Param("slug")

	if err := h.service.DeleteRole(db, slug); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Role deleted", nil))
}

// GetPermissions handles GET /api/v1/admin/permissions
func (h *handler) GetPermissions(c echo.Context) error {
	db := c.Get("db").(*gorm.DB)

	perms, err := h.service.GetPermissions(db)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.Success(perms))
}

// GetPermissionsByRole handles GET /api/v1/admin/roles/:slug/permissions
func (h *handler) GetPermissionsByRole(c echo.Context) error {
	db := c.Get("db").(*gorm.DB)
	slug := c.Param("slug")

	perms, err := h.service.GetPermissionsByRole(db, slug)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.Success(perms))
}

// AssignPermissionsToRole handles POST /api/v1/admin/roles/:slug/permissions
func (h *handler) AssignPermissionsToRole(c echo.Context) error {
	db := c.Get("db").(*gorm.DB)
	slug := c.Param("slug")

	var req struct {
		PermissionCodes []string `json:"permission_codes"`
	}
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	if err := h.service.AssignPermissionsToRole(db, slug, req.PermissionCodes); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Permissions assigned", nil))
}

// RemovePermissionsFromRole handles DELETE /api/v1/admin/roles/:slug/permissions
func (h *handler) RemovePermissionsFromRole(c echo.Context) error {
	db := c.Get("db").(*gorm.DB)
	slug := c.Param("slug")

	var req struct {
		PermissionCodes []string `json:"permission_codes"`
	}
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	if err := h.service.RemovePermissionsFromRole(db, slug, req.PermissionCodes); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Permissions removed", nil))
}

// CheckPermission handles POST /api/v1/admin/check-permission
func (h *handler) CheckPermission(c echo.Context) error {
	db := c.Get("db").(*gorm.DB)

	var req PermissionCheckRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	resp := &PermissionCheckResponse{
		UserID:      req.UserID,
		Permissions: make(map[string]bool),
	}

	for _, code := range req.PermissionCodes {
		has, err := h.service.CheckPermission(db, req.UserID, code)
		if err != nil {
			return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
		}
		resp.Permissions[code] = has
	}

	isSuperAdmin, _ := h.service.CheckSuperAdmin(db, req.UserID)
	resp.IsSuperAdmin = isSuperAdmin

	return c.JSON(http.StatusOK, response.Success(resp))
}
