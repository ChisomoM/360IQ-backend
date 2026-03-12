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

type DepartmentHandler struct {
	departmentService *services.DepartmentService
}

func NewDepartmentHandler(deptService *services.DepartmentService) *DepartmentHandler {
	return &DepartmentHandler{
		departmentService: deptService,
	}
}

// CreateDepartment handles POST /api/v1/departments
func (h *DepartmentHandler) CreateDepartment(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	tenantID := c.Get("tenantID").(string)

	var dept models.Department
	if err := c.Bind(&dept); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	dept.TenantID = tenantID
	if err := h.departmentService.CreateDepartment(tenantDB, &dept); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusCreated, response.Success(dept))
}

// ListDepartments handles GET /api/v1/departments
func (h *DepartmentHandler) ListDepartments(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	tenantID := c.Get("tenantID").(string)
	depts, err := h.departmentService.ListDepartments(tenantDB, tenantID)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to list departments"))
	}

	return c.JSON(http.StatusOK, response.Success(depts))
}

// GetDepartment handles GET /api/v1/departments/:id
func (h *DepartmentHandler) GetDepartment(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid department ID"))
	}

	dept, err := h.departmentService.GetDepartment(tenantDB, id, []string{"ParentDept", "HeadOfDept"})
	if err != nil {
		return c.JSON(http.StatusNotFound, response.Error("Department not found"))
	}

	return c.JSON(http.StatusOK, response.Success(dept))
}

// UpdateDepartment handles PUT /api/v1/departments/:id
func (h *DepartmentHandler) UpdateDepartment(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid department ID"))
	}

	var updates map[string]interface{}
	if err := c.Bind(&updates); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	if err := h.departmentService.UpdateDepartment(tenantDB, id, updates); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to update department"))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Department updated successfully", nil))
}

// DeleteDepartment handles DELETE /api/v1/departments/:id
func (h *DepartmentHandler) DeleteDepartment(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid department ID"))
	}

	if err := h.departmentService.DeleteDepartment(tenantDB, id); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to delete department"))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Department deleted successfully", nil))
}
