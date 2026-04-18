package handlers

import (
	"backend/models"
	"backend/pkg/response"
	"backend/services"
	"net/http"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

type RoleHandler struct {
	roleService *services.RoleService
}

func NewRoleHandler(roleService *services.RoleService) *RoleHandler {
	return &RoleHandler{
		roleService: roleService,
	}
}

// ListRoles returns all roles
// GET /api/v1/roles
func (h *RoleHandler) ListRoles(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	roles, err := h.roleService.ListRoles(tenantDB)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to fetch roles"))
	}

	return c.JSON(http.StatusOK, response.Success(roles))
}

// GetRole returns a specific role
// GET /api/v1/roles/:id
func (h *RoleHandler) GetRole(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid ID format"))
	}
	role, err := h.roleService.GetRole(tenantDB, id)
	if err != nil {
		return c.JSON(http.StatusNotFound, response.Error("Role not found"))
	}

	return c.JSON(http.StatusOK, response.Success(role))
}

// CreateRole creates a new role with permissions
// POST /api/v1/roles
func (h *RoleHandler) CreateRole(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	var req struct {
		Name          string      `json:"name"`
		Description   string      `json:"description"`
		Level         string      `json:"level"`
		PermissionIDs []uuid.UUID `json:"permission_ids"`
	}

	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request payload"))
	}

	role := &models.Role{
		Name:        req.Name,
		Description: req.Description,
		// Level:       req.Level,
	}

	if err := h.roleService.CreateRole(tenantDB, role, req.PermissionIDs); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusCreated, response.SuccessWithMessage("Role created successfully", role))
}

// ListPermissions returns all available permissions
// GET /api/v1/permissions
func (h *RoleHandler) ListPermissions(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	perms, err := h.roleService.ListPermissions(tenantDB)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to fetch permissions"))
	}

	return c.JSON(http.StatusOK, response.Success(perms))
}
