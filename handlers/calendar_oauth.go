package handlers

import (
	// "backend/external/clients"
	"backend/db"
	"backend/pkg/response"
	"backend/services"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	mathRand "math/rand"
	"net/http"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// CalendarOAuthHandler manages OAuth flow for calendar integrations
type CalendarOAuthHandler struct {
	googleOAuthService *services.GoogleOAuthService
	logger             *zap.SugaredLogger
	frontendURL        string
}

// OAuthState represents temporary OAuth state information
type OAuthState struct {
	UserID   string
	TenantID string
}

// Temporary in-memory store for OAuth states (use Redis in production)
var oauthStates = make(map[string]OAuthState)

// NewCalendarOAuthHandler creates a new calendar OAuth handler
func NewCalendarOAuthHandler(googleOAuthService *services.GoogleOAuthService, logger *zap.SugaredLogger, frontendURL string) *CalendarOAuthHandler {
	return &CalendarOAuthHandler{
		googleOAuthService: googleOAuthService,
		logger:             logger,
		frontendURL:        frontendURL,
	}
}

// documentsURL is the frontend page users are sent back to after the OAuth flow.
func (h *CalendarOAuthHandler) documentsURL() string {
	return h.frontendURL + "/admin/documents"
}

// GoogleLoginRequest initiates Google OAuth flow
// GET /api/v1/auth/google-calendar/login
func (h *CalendarOAuthHandler) GoogleLogin(c echo.Context) error {
	h.logger.Info("[CalendarOAuthHandler] Google Calendar login initiated")

	// Get user ID from JWT middleware
	userIDStr, ok := c.Get("user_id").(string)
	if !ok || userIDStr == "" {
		h.logger.Warn("User not authenticated or user_id missing from context")
		return c.JSON(http.StatusUnauthorized, response.Error("User not authenticated"))
	}

	// Get tenant ID from JWT context (set by TenantMiddleware)
	tenantID, ok := c.Get("tenantID").(string)
	if !ok || tenantID == "" {
		h.logger.Warn("Tenant ID missing from context")
		return c.JSON(http.StatusUnauthorized, response.Error("Tenant context missing"))
	}

	// Generate random state for CSRF protection
	state := generateRandomState(32)

	// Store user context with state
	oauthStates[state] = OAuthState{
		UserID:   userIDStr,
		TenantID: tenantID,
	}

	h.logger.Infow("OAuth state stored", "state", state, "userID", userIDStr, "tenantID", tenantID)

	authURL := h.googleOAuthService.GetAuthURL(state)

	return c.JSON(http.StatusOK, map[string]interface{}{
		"auth_url": authURL,
		"state":    state,
	})
}

// GoogleCallback handles the OAuth callback after user grants permission
// GET /api/v1/auth/google-calendar/callback?code=...&state=...
func (h *CalendarOAuthHandler) GoogleCallback(c echo.Context) error {
	h.logger.Info("[CalendarOAuthHandler] Google Calendar OAuth callback received")

	// Get authorization code and state from query params
	code := c.QueryParam("code")
	state := c.QueryParam("state")
	errorParam := c.QueryParam("error")

	// Check for OAuth errors
	if errorParam != "" {
		h.logger.Warnw("OAuth error from Google", "error", errorParam)
		delete(oauthStates, state) // Clean up state
		return c.Redirect(http.StatusFound, h.documentsURL()+"?calendar_error="+errorParam)
	}

	if code == "" {
		h.logger.Warn("Missing authorization code")
		delete(oauthStates, state) // Clean up state
		return c.Redirect(http.StatusFound, h.documentsURL()+"?calendar_error=missing_code")
	}

	// Retrieve user context from state
	oauthState, exists := oauthStates[state]
	if !exists {
		h.logger.Warnw("Invalid or expired state", "state", state)
		return c.Redirect(http.StatusFound, h.documentsURL()+"?calendar_error=invalid_state")
	}

	// Clean up state after use
	delete(oauthStates, state)

	h.logger.Infow("Processing OAuth callback", "state", state, "userID", oauthState.UserID)

	// Exchange code for token (no DB needed yet)
	ctx := c.Request().Context()
	token, err := h.googleOAuthService.ExchangeCodeForToken(ctx, code)
	if err != nil {
		h.logger.Errorw("Failed to exchange code for token", "error", err.Error())
		return c.Redirect(http.StatusFound, h.documentsURL()+"?calendar_error=token_exchange_failed")
	}

	h.logger.Infow("Token acquired successfully", "userID", oauthState.UserID)

	// TODO: Get user info from Google (email, name) using the token
	email := "" // Would extract from OAuth token
	displayName := ""

	// EXEMPT: Google OAuth callback — Google redirects here without JWT or
	// TenantMiddleware, so there is no pre-scoped DB in context. Reconstruct
	// tenant scope from the OAuth state stored when the flow was initiated.
	// Must use a transaction + SET LOCAL because the app DB role is subject to RLS.
	tx := db.GetDB().Begin() // EXEMPT: Google OAuth callback — no TenantMiddleware, reconstructs scope via SET LOCAL below
	if tx.Error != nil {
		h.logger.Errorw("Failed to begin token save transaction", "error", tx.Error)
		return c.Redirect(http.StatusFound, h.documentsURL()+"?calendar_error=save_failed")
	}
	// set_config(name, value, is_local=true) — parameterizable equivalent of
	// SET LOCAL (which rejects bind parameters with a syntax error).
	if err := tx.Exec("SELECT set_config('app.tenant_id', ?, true)", oauthState.TenantID).Error; err != nil {
		tx.Rollback()
		h.logger.Errorw("Failed to set tenant context for token save", "error", err)
		return c.Redirect(http.StatusFound, h.documentsURL()+"?calendar_error=save_failed")
	}
	tenantDB := tx.Where("tenant_id = ?", oauthState.TenantID)

	// Save token to database
	calendarToken, err := h.googleOAuthService.SaveToken(tenantDB, oauthState.UserID, oauthState.TenantID, token, email, displayName)
	if err != nil {
		tx.Rollback()
		h.logger.Errorw("Failed to save calendar token", "error", err.Error(), "userID", oauthState.UserID)
		return c.Redirect(http.StatusFound, h.documentsURL()+"?calendar_error=save_failed")
	}
	if err := tx.Commit().Error; err != nil {
		h.logger.Errorw("Failed to commit token save", "error", err)
		return c.Redirect(http.StatusFound, h.documentsURL()+"?calendar_error=save_failed")
	}

	h.logger.Infow("Calendar token saved successfully", "tokenID", calendarToken.ID, "userID", oauthState.UserID)

	return c.Redirect(http.StatusFound, h.documentsURL()+"?calendar_success=1")
}

// DisconnectGoogleCalendar disconnects the user's Google Calendar
// DELETE /api/v1/auth/google-calendar/disconnect
func (h *CalendarOAuthHandler) DisconnectGoogleCalendar(c echo.Context) error {
	h.logger.Info("[CalendarOAuthHandler] Disconnect Google Calendar requested")

	// Get tenant DB
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	tenantID := c.Get("tenantID").(string)
	userIDStr, ok := c.Get("user_id").(string)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("User not authenticated"))
	}

	// Get user's token to find its ID
	token, err := h.googleOAuthService.GetToken(tenantDB, parseUUID(userIDStr), tenantID)
	if err != nil {
		h.logger.Warnw("Token not found",
			"error", err.Error(),
			"userID", userIDStr,
		)
		return c.JSON(http.StatusNotFound, response.Error("No calendar connected"))
	}

	// Revoke the token
	if err := h.googleOAuthService.RevokeToken(tenantDB, token.ID.String()); err != nil {
		h.logger.Errorw("Failed to revoke token",
			"error", err.Error(),
		)
		return c.JSON(http.StatusInternalServerError, response.Error("Failed to disconnect calendar"))
	}

	h.logger.Infow("Calendar disconnected", "userID", userIDStr)
	return c.JSON(http.StatusOK, response.Success(map[string]interface{}{
		"message": "Calendar disconnected",
	}))
}

// GetConnectionStatus returns the calendar connection status
// GET /api/v1/auth/google-calendar/status
func (h *CalendarOAuthHandler) GetConnectionStatus(c echo.Context) error {
	// Get tenant DB
	tenantDB, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantDB == nil {
		return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
	}

	tenantID := c.Get("tenantID").(string)
	userIDStr, ok := c.Get("user_id").(string)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("User not authenticated"))
	}

	// Check if token exists
	token, err := h.googleOAuthService.GetToken(tenantDB, parseUUID(userIDStr), tenantID)
	if err != nil {
		// Not connected
		return c.JSON(http.StatusOK, map[string]interface{}{
			"connected": false,
		})
	}

	return c.JSON(http.StatusOK, map[string]interface{}{
		"connected":   true,
		"email":       token.Email,
		"displayName": token.DisplayName,
		"expiresAt":   token.ExpiresAt,
		"lastUsed":    token.LastUsed,
	})
}

// generateRandomState generates a random string for CSRF protection
func generateRandomState(length int) string {
	b := make([]byte, length)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", mathRand.Int63())
	}
	return base64.URLEncoding.EncodeToString(b)
}

// parseUUID is a helper to parse string to UUID
func parseUUID(s string) uuid.UUID {
	id, err := uuid.Parse(s)
	if err != nil {
		return uuid.Nil
	}
	return id
}
