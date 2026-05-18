package users

import (
	"backend/models"
	"backend/pkg/response"
	"net/http"
	"strconv"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

// handler is the unexported users HTTP handler implementation.
type handler struct {
	service Service
}

// Compile-time interface check
var _ Handler = (*handler)(nil)

// GetUser handles GET /api/v1/users/:id
func (h *handler) GetUser(c echo.Context) error {
	db := c.Get("db").(*gorm.DB)

	userIDStr := c.Param("id")
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid user ID"))
	}

	dto, err := h.service.GetUserByID(db, userID)
	if err != nil {
		return c.JSON(http.StatusNotFound, response.Error("User not found"))
	}

	return c.JSON(http.StatusOK, response.Success(dto))
}

// ListUsers handles GET /api/v1/admin/users with pagination and filters
func (h *handler) ListUsers(c echo.Context) error {
	db := c.Get("db").(*gorm.DB)

	// Parse pagination
	page, _ := strconv.Atoi(c.QueryParam("page"))
	if page < 1 {
		page = 1
	}
	limit, _ := strconv.Atoi(c.QueryParam("limit"))
	if limit < 1 || limit > 100 {
		limit = 20
	}

	// Build filters
	filters := make(map[string]interface{})
	if roleSlug := c.QueryParam("role_slug"); roleSlug != "" {
		filters["role_slug"] = roleSlug
	}
	if isActive := c.QueryParam("is_active"); isActive != "" {
		filters["is_active"] = isActive == "true"
	}
	if email := c.QueryParam("email"); email != "" {
		filters["email"] = email
	}
	if deptIDStr := c.QueryParam("department_id"); deptIDStr != "" {
		if deptID, err := uuid.Parse(deptIDStr); err == nil {
			filters["department_id"] = deptID
		}
	}

	list, err := h.service.ListUsers(db, page, limit, filters)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to fetch users"))
	}

	return c.JSON(http.StatusOK, response.Success(list))
}

// CreateUser handles POST /api/v1/admin/users
func (h *handler) CreateUser(c echo.Context) error {
	db := c.Get("db").(*gorm.DB)
	actor, ok := c.Get("user").(*models.User)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}

	var req CreateUserRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	// Check privilege escalation: only super_admin can create super_admin users
	if req.RoleSlug == "super_admin" && actor.RoleSlug != "super_admin" {
		return c.JSON(http.StatusForbidden, response.Error("Forbidden: only super_admin can create super_admin users"))
	}

	dto, err := h.service.CreateUser(db, &req)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	return c.JSON(http.StatusCreated, response.SuccessWithMessage("User created successfully", dto))
}

// UpdateUser handles PUT /api/v1/users/:id
func (h *handler) UpdateUser(c echo.Context) error {
	db := c.Get("db").(*gorm.DB)
	actor, ok := c.Get("user").(*models.User)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}

	userIDStr := c.Param("id")
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid user ID"))
	}

	// Users can only update themselves; admins can update anyone
	if actor.ID != userID && actor.RoleSlug != "super_admin" && actor.RoleSlug != "admin" {
		return c.JSON(http.StatusForbidden, response.Error("Forbidden: you can only update your own profile"))
	}

	var req UpdateUserRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	dto, err := h.service.UpdateUser(db, userID, &req)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("User updated successfully", dto))
}

// UpdateUserStatus handles PATCH /api/v1/admin/users/:id/status
func (h *handler) UpdateUserStatus(c echo.Context) error {
	db := c.Get("db").(*gorm.DB)

	userIDStr := c.Param("id")
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid user ID"))
	}

	var req UpdateUserStatusRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	dto, err := h.service.UpdateUserStatus(db, userID, &req)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("User status updated successfully", dto))
}

// DeleteUser handles DELETE /api/v1/admin/users/:id
func (h *handler) DeleteUser(c echo.Context) error {
	db := c.Get("db").(*gorm.DB)

	userIDStr := c.Param("id")
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid user ID"))
	}

	if err := h.service.DeleteUser(db, userID); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to delete user"))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("User deleted successfully", nil))
}

// GetProfile handles GET /api/v1/profile
func (h *handler) GetProfile(c echo.Context) error {
	db := c.Get("db").(*gorm.DB)
	actor, ok := c.Get("user").(*models.User)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}

	dto, err := h.service.GetUserByID(db, actor.ID)
	if err != nil {
		return c.JSON(http.StatusNotFound, response.Error("Profile not found"))
	}

	return c.JSON(http.StatusOK, response.Success(dto))
}

// UpdateProfile handles PUT /api/v1/profile
func (h *handler) UpdateProfile(c echo.Context) error {
	db := c.Get("db").(*gorm.DB)
	actor, ok := c.Get("user").(*models.User)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}

	var req UpdateUserRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	dto, err := h.service.UpdateUser(db, actor.ID, &req)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Profile updated successfully", dto))
}
