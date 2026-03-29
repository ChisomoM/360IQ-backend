package handlers

import (
	"backend/pkg/response"
	"backend/services"
	"net/http"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type AuthHandler struct {
	authService *services.AuthService
	userService *services.UserService
	logger      *zap.SugaredLogger
}

func NewAuthHandler(authService *services.AuthService, userService *services.UserService, logger *zap.SugaredLogger) *AuthHandler {
	return &AuthHandler{
		authService: authService,
		userService: userService,
		logger:      logger,
	}
}

func (h *AuthHandler) Login(c echo.Context) error {
	h.logger.Info("[AuthHandler] Login request received")
	var req services.LoginRequest
	if err := c.Bind(&req); err != nil {
		h.logger.Errorf("[AuthHandler] Failed to bind login request: %v", err)
		return c.JSON(http.StatusBadRequest, response.Error("Invalid request payload"))
	}

	// Get Tenant DB
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, map[string]string{"error": "Database connection error"})
	}

	// Get Tenant ID from context
	tenantID := c.Get("tenantID").(string)

	resp, err := h.authService.Login(tenantDB, req, tenantID)
	if err != nil {
		h.logger.Warnf("[AuthHandler] Login failed for %s: %v", req.Identifier, err)
		return c.JSON(http.StatusUnauthorized, response.Error(err.Error()))
	}

	h.logger.Infof("[AuthHandler] Login successful for %s", req.Identifier)
	return c.JSON(http.StatusOK, response.SuccessWithMessage("Login successful", resp))
}

// Me returns the current user profile
func (h *AuthHandler) Me(c echo.Context) error {
	// Get tenant DB
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	// Get user ID from claims (set by JWTMiddleware)
	userIDStr, ok := c.Get("user_id").(string)
	if !ok {
		// Try to see if it's there but maybe not a string?
		// Actually, let's just be strict for now as JS frontend sends it.
		return c.JSON(http.StatusUnauthorized, response.Error("User identification failed"))
	}
	userID, err := uuid.Parse(userIDStr)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Invalid user ID"))
	}

	// Fetch full user profile
	user, err := h.userService.GetUserByID(tenantDB, userID)
	if err != nil {
		return c.JSON(http.StatusNotFound, response.Error("User not found"))
	}

	return c.JSON(http.StatusOK, response.Success(user))
}
