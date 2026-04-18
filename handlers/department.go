package handlers

import (
	"backend/models"
	"backend/pkg/response"
	"backend/services"
	"net/http"
	"strconv"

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

	dept, err := h.departmentService.GetDepartment(tenantDB, id, []string{"ParentDept"})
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

// ============================================================================
// DEPARTMENT DETAILS ENDPOINTS (Phase 4: Handler Layer)
// ============================================================================

// GetDepartmentUsers handles GET /departments/:id/users?page=1&limit=20
func (h *DepartmentHandler) GetDepartmentUsers(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}
	tenantID := c.Get("tenantID").(string)

	// Parse path parameter
	deptID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid department ID"))
	}

	// Parse query parameters
	page := 1
	limit := 20
	if p := c.QueryParam("page"); p != "" {
		if parsed, err := strconv.Atoi(p); err == nil && parsed > 0 {
			page = parsed
		}
	}
	if l := c.QueryParam("limit"); l != "" {
		if parsed, err := strconv.Atoi(l); err == nil && parsed > 0 {
			limit = parsed
		}
	}

	// Fetch users
	users, total, err := h.departmentService.GetDepartmentUsers(tenantDB, deptID, tenantID, page, limit)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.PrepareListResponse(users, int(total), page, limit))
}

// GetDepartmentStatistics handles GET /departments/:id/statistics
func (h *DepartmentHandler) GetDepartmentStatistics(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}
	tenantID := c.Get("tenantID").(string)

	// Parse path parameter
	deptID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid department ID"))
	}

	// Fetch statistics
	stats, err := h.departmentService.GetDepartmentStatistics(tenantDB, deptID, tenantID)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.Success(stats))
}

// GetDepartmentDocuments handles GET /departments/:id/documents?page=1&limit=20
func (h *DepartmentHandler) GetDepartmentDocuments(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}
	tenantID := c.Get("tenantID").(string)

	// Parse path parameter
	deptID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid department ID"))
	}

	// Parse query parameters
	page := 1
	limit := 20
	if p := c.QueryParam("page"); p != "" {
		if parsed, err := strconv.Atoi(p); err == nil && parsed > 0 {
			page = parsed
		}
	}
	if l := c.QueryParam("limit"); l != "" {
		if parsed, err := strconv.Atoi(l); err == nil && parsed > 0 {
			limit = parsed
		}
	}

	// Fetch documents
	documents, total, err := h.departmentService.GetDepartmentDocuments(tenantDB, deptID, tenantID, page, limit)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.PrepareListResponse(documents, int(total), page, limit))
}

// AssignUsers handles POST /departments/:id/users
// Request body: { "user_ids": ["uuid1", "uuid2", ...] }
func (h *DepartmentHandler) AssignUsers(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}
	tenantID := c.Get("tenantID").(string)

	// Parse path parameter
	deptID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid department ID"))
	}

	// Parse request body
	var req struct {
		UserIDs []uuid.UUID `json:"user_ids"`
	}
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	if len(req.UserIDs) == 0 {
		return c.JSON(http.StatusBadRequest, response.Error("At least one user ID is required"))
	}

	// Assign users
	if err := h.departmentService.AssignUsersToDepartment(tenantDB, deptID, tenantID, req.UserIDs); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Users assigned to department", nil))
}

// RemoveUser handles DELETE /departments/:id/users/:userId
func (h *DepartmentHandler) RemoveUser(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}
	tenantID := c.Get("tenantID").(string)

	// Parse path parameters
	deptID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid department ID"))
	}

	userID, err := uuid.Parse(c.Param("userId"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid user ID"))
	}

	// Remove user
	if err := h.departmentService.RemoveUserFromDepartment(tenantDB, deptID, userID, tenantID); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("User removed from department", nil))
}

// ToggleHead handles PUT /departments/:id/users/:userId/head
// Request body: { "is_dept_head": true|false }
func (h *DepartmentHandler) ToggleHead(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}
	tenantID := c.Get("tenantID").(string)

	// Parse path parameters
	deptID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid department ID"))
	}

	userID, err := uuid.Parse(c.Param("userId"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid user ID"))
	}

	// Parse request body
	var req struct {
		IsDeptHead bool `json:"is_dept_head"`
	}
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	// Update flag
	if err := h.departmentService.ToggleDepartmentHead(tenantDB, deptID, userID, tenantID, req.IsDeptHead); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Head status updated", nil))
}

// UpdateUserPermissions handles PUT /departments/:id/users/:userId/permissions
// Request body: { "permission_codes": ["permission1", "permission2", ...] }
func (h *DepartmentHandler) UpdateUserPermissions(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}
	tenantID := c.Get("tenantID").(string)

	// Parse path parameters
	deptID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid department ID"))
	}

	userID, err := uuid.Parse(c.Param("userId"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid user ID"))
	}

	// Parse request body
	var req struct {
		PermissionCodes []string `json:"permission_codes"`
	}
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	// Update permissions
	if err := h.departmentService.UpdateUserDepartmentPermissions(tenantDB, deptID, userID, tenantID, req.PermissionCodes); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Permissions updated", nil))
}

// SearchUsers handles GET /departments/users/search?q=...&limit=...&department_id=...
func (h *DepartmentHandler) SearchUsers(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}
	tenantID := c.Get("tenantID").(string)

	// Parse query parameters
	query := c.QueryParam("q")
	if query == "" {
		return c.JSON(http.StatusBadRequest, response.Error("Search query is required"))
	}

	limit := 50
	if l := c.QueryParam("limit"); l != "" {
		if parsed, err := strconv.Atoi(l); err == nil && parsed > 0 {
			limit = parsed
		}
	}

	deptID := c.QueryParam("department_id")

	// Search users
	results, err := h.departmentService.SearchUsersForDepartment(tenantDB, tenantID, deptID, query, limit)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.Success(results))
}
