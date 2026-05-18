package auth

import (
	"backend/db"
	"backend/models"
	"backend/pkg/response"
	"net/http"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

// handler is the unexported auth HTTP handler implementation.
type handler struct {
	service Service
}

// Compile-time interface check
var _ Handler = (*handler)(nil)

// Login handles POST /api/v1/auth/login
// Uses the global unscoped DB — the auth group has no TenantMiddleware.
func (h *handler) Login(c echo.Context) error {
	var req LoginRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	resp, err := h.service.Login(db.GetDB(), &req)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Login successful", resp))
}

// Register handles POST /api/v1/auth/register
// Uses the global unscoped DB — the auth group has no TenantMiddleware.
func (h *handler) Register(c echo.Context) error {
	var req RegisterRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	if err := h.service.Register(db.GetDB(), &req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	return c.JSON(http.StatusCreated, response.SuccessWithMessage("User registered successfully", nil))
}

// RefreshToken handles POST /api/v1/auth/refresh-token
// Uses the global unscoped DB — the auth group has no TenantMiddleware.
func (h *handler) RefreshToken(c echo.Context) error {
	var req RefreshTokenRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	resp, err := h.service.RefreshToken(db.GetDB(), req.Token)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Token refreshed", resp))
}

// RequestPasswordReset handles POST /api/v1/auth/forgot-password
// Uses the global unscoped DB — the auth group has no TenantMiddleware.
func (h *handler) RequestPasswordReset(c echo.Context) error {
	var req struct {
		Email string `json:"email"`
	}
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	if err := h.service.RequestPasswordReset(db.GetDB(), req.Email); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Password reset email sent", nil))
}

// ResetPassword handles POST /api/v1/auth/reset-password
// Uses the global unscoped DB — the auth group has no TenantMiddleware.
func (h *handler) ResetPassword(c echo.Context) error {
	var req PasswordResetRequest
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	if err := h.service.ResetPassword(db.GetDB(), &req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Password reset successful", nil))
}

// Verify handles POST /api/v1/auth/verify (for email verification)
func (h *handler) Verify(c echo.Context) error {
	var req struct {
		Token string `json:"token"`
	}
	if err := c.Bind(&req); err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request body"))
	}

	// TODO: Implement email verification token validation

	return c.JSON(http.StatusOK, response.SuccessWithMessage("Email verified", nil))
}

// Me handles GET /api/v1/auth/me — returns the current user's profile.
// This route is on the protected api group so TenantMiddleware has set db in context.
func (h *handler) Me(c echo.Context) error {
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	userIDStr, ok := c.Get("user_id").(string)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Invalid user ID"))
	}

	var user models.User
	if err := tenantDB.Preload("Role").First(&user, userID).Error; err != nil {
		return c.JSON(http.StatusNotFound, response.Error("User not found"))
	}

	return c.JSON(http.StatusOK, response.Success(user))
}
