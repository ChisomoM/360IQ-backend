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

type AdminUserHandler struct {
	userService *services.AdminUserService
	rbacService *services.RBACService
}

func NewAdminUserHandler(userService *services.AdminUserService, rbacService *services.RBACService) *AdminUserHandler {
	return &AdminUserHandler{
		userService: userService,
		rbacService: rbacService,
	}
}

// CreateUser creates new user
// POST /api/v1/admin/users
// Request body: { "email": "...", "password": "...", "role_slug": "...", "first_name": "...", ... }
func (h *AdminUserHandler) CreateUser(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	var req struct {
		models.User
		Password string `json:"password"`
	}
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request payload"))
	}

	// Get actor user ID for privilege escalation check
	actorUserIDStr := c.Get("user_id").(string)
	actorUserID, _ := uuid.Parse(actorUserIDStr)

	// Check privilege escalation for super_admin role assignment
	if req.RoleSlug == "super_admin" {
		isSuperAdmin, err := h.rbacService.CheckSuperAdmin(tenantDB, actorUserID)
		if err != nil {
			return c.JSON(http.StatusInternalServerError, response.Error("Failed to verify permissions"))
		}
		if !isSuperAdmin {
			return c.JSON(http.StatusForbidden, response.Error("Forbidden: only super_admin can create super_admin users"))
		}
	}

	if err := h.userService.CreateUser(tenantDB, &req.User, req.Password); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	return c.JSON(http.StatusCreated, response.SuccessWithMessage("User created successfully", req.User))
}

// ListUsers returns paginated user list with filters
// GET /api/v1/admin/users?page=1&limit=20&role_slug=admin&is_active=true&email=test
func (h *AdminUserHandler) ListUsers(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)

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
	if isActiveStr := c.QueryParam("is_active"); isActiveStr != "" {
		filters["is_active"] = isActiveStr == "true"
	}
	if email := c.QueryParam("email"); email != "" {
		filters["email"] = email
	}

	users, total, err := h.userService.ListUsers(tenantDB, page, limit, filters)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to fetch users"))
	}

	return c.JSON(http.StatusOK, response.PrepareListResponse(users, int(total), page, limit))
}

// GetUserByID fetches single user by ID
// GET /api/v1/admin/users/:userId
func (h *AdminUserHandler) GetUserByID(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)
	userIDStr := c.Param("userId")

	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid user ID"))
	}

	user, err := h.userService.GetUserByID(tenantDB, userID)
	if err != nil {
		return c.JSON(http.StatusNotFound, response.Error("User not found"))
	}

	return c.JSON(http.StatusOK, response.Success(user))
}

// UpdateUser updates user fields
// PUT /api/v1/admin/users/:userId
// Request body: { "first_name": "...", "is_active": true, ... }
func (h *AdminUserHandler) UpdateUser(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)
	userIDStr := c.Param("userId")

	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid user ID"))
	}

	var updates map[string]interface{}
	if err := c.Bind(&updates); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request payload"))
	}

	if err := h.userService.UpdateUser(tenantDB, userID, updates); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to update user"))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("User updated successfully", nil))
}

// UpdateUserRole changes user role
// PUT /api/v1/admin/users/:userId/role
// Request body: { "role_slug": "admin" }
func (h *AdminUserHandler) UpdateUserRole(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)
	userIDStr := c.Param("userId")

	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid user ID"))
	}

	var req struct {
		RoleSlug string `json:"role_slug"`
	}
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request payload"))
	}

	// Get actor user ID for privilege escalation check
	actorUserIDStr := c.Get("user_id").(string)
	actorUserID, _ := uuid.Parse(actorUserIDStr)

	if err := h.userService.UpdateUserRole(tenantDB, userID, req.RoleSlug, actorUserID); err != nil {
		if err.Error() == "forbidden: only super_admin can assign super_admin role" {
			return c.JSON(http.StatusForbidden, response.Error(err.Error()))
		}
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("User role updated successfully", nil))
}

// DeleteUser soft deletes user
// DELETE /api/v1/admin/users/:userId
func (h *AdminUserHandler) DeleteUser(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)
	userIDStr := c.Param("userId")

	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid user ID"))
	}

	if err := h.userService.DeleteUser(tenantDB, userID); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to delete user"))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("User deleted successfully", nil))
}

// ChangePassword changes user password
// POST /api/v1/admin/users/:userId/password
// Request body: { "password": "new_password" }
func (h *AdminUserHandler) ChangePassword(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)
	userIDStr := c.Param("userId")

	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid user ID"))
	}

	var req struct {
		Password string `json:"password"`
	}
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request payload"))
	}

	if len(req.Password) < 6 {
		return c.JSON(http.StatusBadRequest, response.Error("Password must be at least 6 characters"))
	}

	if err := h.userService.ChangePassword(tenantDB, userID, req.Password); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to change password"))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Password changed successfully", nil))
}

// ToggleUserStatus toggles user active status
// POST /api/v1/admin/users/:userId/toggle-status
func (h *AdminUserHandler) ToggleUserStatus(c echo.Context) error {
	tenantDB := c.Get("db").(*gorm.DB)
	userIDStr := c.Param("userId")

	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid user ID"))
	}

	if err := h.userService.ToggleUserStatus(tenantDB, userID); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to toggle user status"))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("User status toggled successfully", nil))
}
