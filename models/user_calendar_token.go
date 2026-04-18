package models

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// UserCalendarToken stores OAuth tokens for calendar integrations
type UserCalendarToken struct {
	BaseModel

	// User Association
	UserID   uuid.UUID `json:"user_id" gorm:"type:uuid;index;not null"`
	User     User      `json:"user,omitempty" gorm:"foreignKey:UserID;constraint:OnDelete:CASCADE"`
	TenantID string    `json:"tenant_id" gorm:"index;not null"`

	// Provider Information
	Provider    string `json:"provider" gorm:"index;not null"` // "google_calendar", "outlook", "microsoft_calendar"
	ProviderID  string `json:"provider_id"`                    // OAuth account ID from provider
	Email       string `json:"email"`                          // Email account used for this provider
	DisplayName string `json:"display_name"`                   // Display name from provider

	// OAuth Tokens (encrypted)
	AccessToken  string    `json:"access_token,omitempty" gorm:"type:text"` // Never expose in JSON responses
	RefreshToken string    `json:"refresh_token,omitempty" gorm:"type:text"`
	TokenType    string    `json:"token_type"`             // "Bearer"
	ExpiresAt    time.Time `json:"expires_at"`             // When token expires
	Scope        string    `json:"scope" gorm:"type:text"` // Granted scopes

	// Status
	IsActive bool       `json:"is_active" gorm:"default:true;index"`
	LastUsed *time.Time `json:"last_used"` // Track usage for monitoring

	// Unique constraint: one user can't have multiple tokens for same provider
	// (Enforced by unique index: user_id + provider)
}

// TableName specifies the table name
func (UserCalendarToken) TableName() string {
	return "user_calendar_tokens"
}

// MarshalJSON prevents exposure of sensitive tokens in API responses
func (u *UserCalendarToken) MarshalJSON() ([]byte, error) {
	type Alias UserCalendarToken
	return json.Marshal(&struct {
		*Alias
		AccessToken  string `json:"access_token,omitempty"`
		RefreshToken string `json:"refresh_token,omitempty"`
	}{
		Alias:        (*Alias)(u),
		AccessToken:  "",
		RefreshToken: "",
	})
}
