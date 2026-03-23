package handlers

import (
	"backend/models"
	"backend/pkg/response"
	"backend/services"
	"errors"
	"fmt"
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

// AssignRegions updates assigned regions for a user
// POST /api/v1/users/:id/regions
func (h *UserHandler) AssignRegions(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid ID format"))
	}

	var req struct {
		Regions []string `json:"regions"`
	}
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	reviewerID := uuid.Nil
	reviewerIDStr, ok := c.Get("user_id").(string)
	if ok {
		reviewerID, _ = uuid.Parse(reviewerIDStr)
	}

	if err := h.userService.AssignRegions(tenantDB, id, req.Regions, reviewerID); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to request region assignment"))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Region assignment request submitted for approval", nil))
}

// DownloadMembershipForm generates and downloads the PDF membership form
// GET /api/v1/users/:id/download-form
func (h *UserHandler) DownloadMembershipForm(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid ID format"))
	}
	user, err := h.userService.GetUserByID(tenantDB, id)
	if err != nil {
		return c.JSON(http.StatusNotFound, response.Error("User not found"))
	}

	pdfBytes, err := h.pdfService.GenerateMembershipForm(user)
	if err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to generate PDF"))
	}

	filename := fmt.Sprintf("Membership_Form_%s_%s.pdf", user.FirstName, user.LastName)
	c.Response().Header().Set(echo.HeaderContentDisposition, fmt.Sprintf("attachment; filename=%s", filename))
	return c.Blob(http.StatusOK, "application/pdf", pdfBytes)
}

// CreateUser handles direct user creation by admin
// POST /api/v1/users
func (h *UserHandler) CreateUser(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	var req struct {
		Email       string             `json:"email"`
		Password    string             `json:"password"`
		AccountType models.AccountType `json:"account_type"`
		FirstName   string             `json:"first_name"`
		LastName    string             `json:"last_name"`
		RoleID      string             `json:"role_id"`
		RoleName    string             `json:"role_name"`
		Regions     []string           `json:"regions"`
		IsActive    *bool              `json:"is_active"`
		IsVerified  *bool              `json:"is_verified"`
	}

	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	if req.Email == "" || req.Password == "" {
		return c.JSON(http.StatusBadRequest, response.Error("Email and Password are required"))
	}

	if strings.TrimSpace(req.RoleID) == "" && strings.TrimSpace(req.RoleName) == "" {
		return c.JSON(http.StatusBadRequest, response.Error("role_id or role_name is required"))
	}

	resolvedRoleID := uuid.Nil
	if strings.TrimSpace(req.RoleID) != "" {
		parsedRoleID, err := uuid.Parse(req.RoleID)
		if err != nil {
			return c.JSON(http.StatusBadRequest, response.Error("Invalid role_id format"))
		}

		var role models.Role
		if err := tenantDB.Select("id").First(&role, "id = ?", parsedRoleID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return c.JSON(http.StatusBadRequest, response.Error("role_id does not exist"))
			}
			return c.JSON(http.StatusInternalServerError, response.Error("Failed to validate role"))
		}

		resolvedRoleID = parsedRoleID
	} else {
		var role models.Role
		if err := tenantDB.Select("id").Where("LOWER(name) = ?", strings.ToLower(strings.TrimSpace(req.RoleName))).First(&role).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return c.JSON(http.StatusBadRequest, response.Error("role_name does not exist"))
			}
			return c.JSON(http.StatusInternalServerError, response.Error("Failed to resolve role_name"))
		}
		resolvedRoleID = role.ID
	}

	user := models.User{
		Email:       strings.TrimSpace(req.Email),
		FirstName:   strings.TrimSpace(req.FirstName),
		LastName:    strings.TrimSpace(req.LastName),
		RoleID:      resolvedRoleID,
		AccountType: req.AccountType,
	}

	if req.IsActive != nil {
		user.IsActive = *req.IsActive
	}
	if req.IsVerified != nil {
		user.IsVerified = *req.IsVerified
	}

	if err := h.userService.CreateUser(tenantDB, &user, req.Password, req.Regions); err != nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to create user: "+err.Error()))
	}

	return c.JSON(http.StatusCreated, response.SuccessWithMessage("User created successfully", user))
}
