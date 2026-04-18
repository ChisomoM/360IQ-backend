package handlers

import (
	"backend/models"
	"backend/pkg/response"
	"backend/services"
	"net/http"

	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

type PermissionHandler struct {
	permService *services.PermissionService
}

func NewPermissionHandler(permService *services.PermissionService) *PermissionHandler {
	return &PermissionHandler{
		permService: permService,
	}
}

// ListPermissions returns all available permissions
// GET /api/v1/admin/permissions
func (h *PermissionHandler) ListPermissions(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)

	permissions, err := h.permService.ListPermissions(tenantDB)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to fetch permissions"))
	}

	return c.JSON(http.StatusOK, response.Success(permissions))
}

// CreatePermission creates new permission
// POST /api/v1/admin/permissions
// Request body: { "code": "users.read", "description": "..." }
func (h *PermissionHandler) CreatePermission(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)

	var perm models.Permission
	if err := c.Bind(&perm); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request payload"))
	}

	if err := h.permService.CreatePermission(tenantDB, &perm); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	return c.JSON(http.StatusCreated, response.SuccessWithMessage("Permission created successfully", perm))
}

// GetPermissionByCode fetches permission by code
// GET /api/v1/admin/permissions/:code
func (h *PermissionHandler) GetPermissionByCode(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)
	code := c.Param("code")

	perm, err := h.permService.GetPermissionByCode(tenantDB, code)
	if err != nil {
		return c.JSON(http.StatusNotFound, response.Error("Permission not found"))
	}

	return c.JSON(http.StatusOK, response.Success(perm))
}
