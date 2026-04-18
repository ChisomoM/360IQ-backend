package handlers

import (
	"backend/pkg/response"
	"backend/services"
	"net/http"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

type UserDepartmentHandler struct {
	deptService *services.UserDepartmentService
}

func NewUserDepartmentHandler(deptService *services.UserDepartmentService) *UserDepartmentHandler {
	return &UserDepartmentHandler{
		deptService: deptService,
	}
}

// AssignToDepartment assigns user to department
// POST /api/v1/admin/users/:userId/departments
// Request body: { "department_id": "uuid" }
func (h *UserDepartmentHandler) AssignToDepartment(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)
	userIDStr := c.Param("userId")

	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid user ID"))
	}

	var req struct {
		DepartmentID uuid.UUID `json:"department_id"`
	}
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request payload"))
	}

	assignment, err := h.deptService.AssignToDepartment(tenantDB, userID, req.DepartmentID)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	return c.JSON(http.StatusCreated, response.SuccessWithMessage("User assigned to department successfully", assignment))
}

// GetUserDepartments lists departments for user
// GET /api/v1/admin/users/:userId/departments
func (h *UserDepartmentHandler) GetUserDepartments(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)
	userIDStr := c.Param("userId")

	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid user ID"))
	}

	departments, err := h.deptService.GetUserDepartments(tenantDB, userID)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to fetch departments"))
	}

	return c.JSON(http.StatusOK, response.Success(departments))
}

// RemoveFromDepartment removes user from department
// DELETE /api/v1/admin/users/:userId/departments/:deptId
func (h *UserDepartmentHandler) RemoveFromDepartment(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)
	userIDStr := c.Param("userId")
	deptIDStr := c.Param("deptId")

	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid user ID"))
	}

	deptID, err := uuid.Parse(deptIDStr)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid department ID"))
	}

	if err := h.deptService.RemoveFromDepartment(tenantDB, userID, deptID); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to remove department assignment"))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Department assignment removed successfully", nil))
}
