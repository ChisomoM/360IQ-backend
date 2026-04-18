package services

import (
	"context"
	"fmt"
	"time"

	"backend/models"
	config "backend/pkg"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
	"gorm.io/gorm"
)

// GoogleOAuthService manages Google Calendar OAuth tokens and permissions
type GoogleOAuthService struct {
	config *config.Config
	logger *zap.SugaredLogger
}

// NewGoogleOAuthService creates a new Google OAuth service
func NewGoogleOAuthService(cfg *config.Config, logger *zap.SugaredLogger) *GoogleOAuthService {
	return &GoogleOAuthService{
		config: cfg,
		logger: logger,
	}
}

// GetOAuth2Config returns the OAuth2 configuration for Google Calendar
func (s *GoogleOAuthService) GetOAuth2Config() *oauth2.Config {
	return &oauth2.Config{
		ClientID:     s.config.GoogleClientID,
		ClientSecret: s.config.GoogleClientSecret,
		RedirectURL:  s.config.GoogleOAuthCallbackURL,
		Scopes: []string{
			"https://www.googleapis.com/auth/calendar.events",
			"https://www.googleapis.com/auth/calendar",
		},
		Endpoint: google.Endpoint,
	}
}

// GetAuthURL generates the OAuth authorization URL
func (s *GoogleOAuthService) GetAuthURL(state string) string {
	return s.GetOAuth2Config().AuthCodeURL(state, oauth2.AccessTypeOffline)
}

// ExchangeCodeForToken exchanges an authorization code for an access token
func (s *GoogleOAuthService) ExchangeCodeForToken(ctx context.Context, code string) (*oauth2.Token, error) {
	token, err := s.GetOAuth2Config().Exchange(ctx, code)
	if err != nil {
		s.logger.Errorw("Failed to exchange authorization code",
			"error", err.Error(),
		)
		return nil, fmt.Errorf("exchanging code for token: %w", err)
	}

	s.logger.Infow("Successfully exchanged authorization code for token",
		"expiresIn", token.Expiry.Sub(time.Now()),
	)

	return token, nil
}

// SaveToken saves or updates a user's calendar token in the database
func (s *GoogleOAuthService) SaveToken(db *gorm.DB, userID string, tenantID string, token *oauth2.Token, email string, displayName string) (*models.UserCalendarToken, error) {
	if token == nil {
		return nil, fmt.Errorf("token cannot be nil")
	}

	// Parse userID to UUID
	userUUID, err := uuid.Parse(userID)
	if err != nil {
		return nil, fmt.Errorf("invalid userID: %w", err)
	}

	// Check if token already exists
	var existingToken models.UserCalendarToken
	result := db.Where("user_id = ? AND tenant_id = ? AND provider = ? AND deleted_at IS NULL", userUUID, tenantID, "google_calendar").
		First(&existingToken)

	calendarToken := models.UserCalendarToken{
		UserID:       userUUID,
		TenantID:     tenantID,
		Provider:     "google_calendar",
		AccessToken:  token.AccessToken,
		RefreshToken: token.RefreshToken,
		TokenType:    token.TokenType,
		ExpiresAt:    token.Expiry,
		Scope:        "https://www.googleapis.com/auth/calendar.events https://www.googleapis.com/auth/calendar",
		Email:        email,
		DisplayName:  displayName,
		IsActive:     true,
	}

	if result.Error == gorm.ErrRecordNotFound {
		// Create new token
		if err := db.Create(&calendarToken).Error; err != nil {
			s.logger.Errorw("Failed to save calendar token",
				"error", err.Error(),
				"userID", userID,
			)
			return nil, fmt.Errorf("saving token: %w", err)
		}
		s.logger.Infow("Calendar token saved",
			"userID", userID,
			"provider", "google_calendar",
		)
	} else if result.Error != nil {
		return nil, fmt.Errorf("querying existing token: %w", result.Error)
	} else {
		// Update existing token
		calendarToken.ID = existingToken.ID
		if err := db.Save(&calendarToken).Error; err != nil {
			s.logger.Errorw("Failed to update calendar token",
				"error", err.Error(),
				"userID", userID,
			)
			return nil, fmt.Errorf("updating token: %w", err)
		}
		s.logger.Infow("Calendar token updated",
			"userID", userID,
			"provider", "google_calendar",
		)
	}

	return &calendarToken, nil
}

// GetToken retrieves a user's active calendar token
func (s *GoogleOAuthService) GetToken(db *gorm.DB, userID uuid.UUID, tenantID string) (*models.UserCalendarToken, error) {
	var token models.UserCalendarToken
	if err := db.Where("user_id = ? AND tenant_id = ? AND provider = ? AND is_active = true AND deleted_at IS NULL", userID, tenantID, "google_calendar").
		First(&token).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, fmt.Errorf("no active calendar token found for user")
		}
		return nil, fmt.Errorf("querying token: %w", err)
	}

	return &token, nil
}

// ConvertToOAuth2Token converts a UserCalendarToken to oauth2.Token
func (s *GoogleOAuthService) ConvertToOAuth2Token(token *models.UserCalendarToken) *oauth2.Token {
	if token == nil {
		return nil
	}

	return &oauth2.Token{
		AccessToken:  token.AccessToken,
		RefreshToken: token.RefreshToken,
		TokenType:    token.TokenType,
		Expiry:       token.ExpiresAt,
	}
}

// UpdateTokenLastUsed updates the last_used timestamp for a token
func (s *GoogleOAuthService) UpdateTokenLastUsed(db *gorm.DB, tokenID string) error {
	now := time.Now()
	if err := db.Model(&models.UserCalendarToken{}).
		Where("id = ?", tokenID).
		Update("last_used", now).Error; err != nil {
		s.logger.Errorw("Failed to update token last_used",
			"error", err.Error(),
		)
		return fmt.Errorf("updating last_used: %w", err)
	}
	return nil
}

// RevokeToken deactivates a token
func (s *GoogleOAuthService) RevokeToken(db *gorm.DB, tokenID string) error {
	if err := db.Model(&models.UserCalendarToken{}).
		Where("id = ?", tokenID).
		Update("is_active", false).Error; err != nil {
		s.logger.Errorw("Failed to revoke token",
			"error", err.Error(),
		)
		return fmt.Errorf("revoking token: %w", err)
	}

	s.logger.Infow("Token revoked", "tokenID", tokenID)
	return nil
}
