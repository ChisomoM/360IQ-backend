package handlers

import (
	"backend/models"
	"backend/pkg/response"
	"backend/services"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

type UserHandler struct {
	userService *services.UserService
	pdfService  *services.PDFService
}

func NewUserHandler(userService *services.UserService, pdfService *services.PDFService) *UserHandler {
	return &UserHandler{
		userService: userService,
		pdfService:  pdfService,
	}
}

// ListUsers returns a paginated list of users (filtered by regional scope)
// GET /api/v1/users
func (h *UserHandler) ListUsers(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	actor, ok := c.Get("user").(*models.User)
	if !ok {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to identify requesting user"))
	}

	page, _ := strconv.Atoi(c.QueryParam("page"))
	if page < 1 {
		page = 1
	}
	limit, _ := strconv.Atoi(c.QueryParam("limit"))
	if limit < 1 {
		limit = 20
	}
	offset := (page - 1) * limit

	filters := map[string]interface{}{
		"status":   c.QueryParam("status"),
		"search":   c.QueryParam("search"),
		"district": c.QueryParam("district"),
		"province": c.QueryParam("province"),
	}

	users, total, err := h.userService.ListUsers(tenantDB, actor, filters, offset, limit)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to fetch users"))
	}

	// Mask passwords in response
	for i := range users {
		users[i].PasswordHash = ""
	}

	return c.JSON(http.StatusOK, response.PrepareListResponse(users, int(total), page, limit))
}

// ApproveUser marks a user as verified and active
// POST /api/v1/users/:id/approve
func (h *UserHandler) ApproveUser(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid ID format"))
	}
	if err := h.userService.ApproveUser(tenantDB, id); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to approve user: "+err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("User approved successfully", nil))
}

// RejectUser deletes a user (for now, or marks as rejected)
// POST /api/v1/users/:id/reject
func (h *UserHandler) RejectUser(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid ID format"))
	}
	// For now, let's just delete the user. In the future, we might want to flag as rejected.
	if err := tenantDB.Delete(&models.User{}, id).Error; err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to reject user"))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("User rejected and removed successfully", nil))
}

// ToggleUserActive enables/disables a user account
// POST /api/v1/users/:id/toggle-active
func (h *UserHandler) ToggleUserActive(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid ID format"))
	}

	var req struct {
		IsActive bool `json:"is_active"`
	}
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	if err := h.userService.UpdateUserStatus(tenantDB, id, req.IsActive); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to update user status"))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("User status updated successfully", nil))
}

// UpdateUserProfile updates user profile details
// PUT /api/v1/users/:id
func (h *UserHandler) UpdateUserProfile(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid ID format"))
	}

	var updates map[string]interface{}
	if err := c.Bind(&updates); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	if err := h.userService.UpdateProfile(tenantDB, id, updates); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to update profile"))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Profile updated successfully", nil))
}

// BulkToggleActive updates status for multiple users
// POST /api/v1/users/bulk-active
func (h *UserHandler) BulkToggleActive(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	var req struct {
		IDs      []uuid.UUID `json:"ids"`
		IsActive bool        `json:"is_active"`
	}
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	if err := h.userService.BulkUpdateStatus(tenantDB, req.IDs, req.IsActive); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to update status for some users"))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Bulk update completed successfully", nil))
}

// CreateUser handles direct user creation by admin
// POST /api/v1/users
func (h *UserHandler) CreateUser(c echo.Context) error {
	tenantID, ok := c.Get("tenantID").(string)
	if !ok || tenantID == "" {
		return c.JSON(http.StatusInternalServerError, response.Error("Tenant context missing"))
	}
	// Use the middleware-scoped DB (WHERE tenant_id = ?), not db.GetDB().
	// Reaching for db.GetDB() here was the original bypass — the existing
	// queries below add tenant_id explicitly which is correct, but the goal
	// is consistency: all handlers read from the same scoped session so that
	// Phase 2's RLS / SET LOCAL app.tenant_id remains coherent.
	uDB, ok := c.Get("db").(*gorm.DB)
	if !ok || uDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	var req struct {
		Identifier    string             `json:"identifier"`
		Password      string             `json:"password"`
		AccountType   models.AccountType `json:"account_type"`
		FirstName     string             `json:"first_name"`
		LastName      string             `json:"last_name"`
		RoleID        string             `json:"role_id"`
		RoleName      string             `json:"role_name"`
		Position      string             `json:"position"`
		DepartmentIDs []string           `json:"department_ids"`
		Regions       []string           `json:"regions"`
		IsActive      *bool              `json:"is_active"`
		IsVerified    *bool              `json:"is_verified"`
	}

	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	if strings.TrimSpace(req.Identifier) == "" || req.Password == "" {
		return c.JSON(http.StatusBadRequest, response.Error("Email and Password are required"))
	}

	resolvedRoleSlug := "user" // default
	if strings.TrimSpace(req.RoleID) != "" {
		roleSlug := strings.TrimSpace(req.RoleID)
		var role models.Role
		if err := uDB.Where("tenant_id = ? AND slug = ? AND is_system = ?", tenantID, roleSlug, true).First(&role).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return c.JSON(http.StatusBadRequest, response.Error("role_id (slug) does not exist as a system role"))
			}
			return c.JSON(http.StatusInternalServerError, response.Error("Failed to validate role"))
		}
		resolvedRoleSlug = roleSlug
	} else if strings.TrimSpace(req.RoleName) != "" {
		var role models.Role
		if err := uDB.Where("tenant_id = ? AND LOWER(name) = ? AND is_system = ?", tenantID, strings.ToLower(strings.TrimSpace(req.RoleName)), true).First(&role).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return c.JSON(http.StatusBadRequest, response.Error("role_name does not exist as a system role"))
			}
			return c.JSON(http.StatusInternalServerError, response.Error("Failed to resolve role_name"))
		}
		resolvedRoleSlug = role.Slug
	}

	// Check duplicate email within tenant
	var emailCount int64
	uDB.Model(&models.User{}).Where("tenant_id = ? AND email = ?", tenantID, strings.TrimSpace(req.Identifier)).Count(&emailCount)
	if emailCount > 0 {
		return c.JSON(http.StatusConflict, response.Error("A user with this email already exists"))
	}

	user := models.User{
		TenantID:    tenantID,
		Email:       strings.TrimSpace(req.Identifier),
		FirstName:   strings.TrimSpace(req.FirstName),
		LastName:    strings.TrimSpace(req.LastName),
		RoleSlug:    resolvedRoleSlug,
		AccountType: req.AccountType,
		Position:    strings.TrimSpace(req.Position),
		IsActive:    true,
		IsVerified:  true,
	}

	if req.IsActive != nil {
		user.IsActive = *req.IsActive
	}
	if req.IsVerified != nil {
		user.IsVerified = *req.IsVerified
	}

	if err := h.userService.CreateUser(uDB, tenantID, &user, req.Password); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to create user: "+err.Error()))
	}

	// Assign departments if provided
	if len(req.DepartmentIDs) > 0 {
		for _, deptID := range req.DepartmentIDs {
			if strings.TrimSpace(deptID) != "" {
				userDept := models.UserDepartment{
					TenantID:     tenantID,
					UserID:       user.ID,
					DepartmentID: uuid.MustParse(deptID),
				}
				if err := uDB.Create(&userDept).Error; err != nil {
					return c.JSON(http.StatusInternalServerError, response.Error("Failed to assign department: "+err.Error()))
				}
			}
		}
	}

	return c.JSON(http.StatusCreated, response.SuccessWithMessage("User created successfully", user))
}
