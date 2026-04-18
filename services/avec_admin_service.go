package services

import (
	"backend/models"
	config "backend/pkg"
	"errors"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type AvecAdminService struct {
	cfg    *config.Config
	logger *zap.SugaredLogger
}

type AvecAdminLoginRequest struct {
	Email    string `json:"email" binding:"required"`
	Password string `json:"password" binding:"required"`
}

type AvecAdminLoginResponse struct {
	Token    string `json:"token"`
	Email    string `json:"email"`
	Role     string `json:"role"`
	UserType string `json:"user_type"` // Always "controlhub_admin" — mirrors frontend AccountType
}

// NewAvecAdminService creates a new AvecAdminService instance
func NewAvecAdminService(cfg *config.Config, logger *zap.SugaredLogger) *AvecAdminService {
	return &AvecAdminService{
		cfg:    cfg,
		logger: logger,
	}
}

// LoginAvecAdmin validates email/password against meta DB AvecAdmin table and returns JWT
func (s *AvecAdminService) LoginAvecAdmin(db *gorm.DB, req AvecAdminLoginRequest) (*AvecAdminLoginResponse, error) {
	var sa models.AvecAdmin
	if err := db.Where("email = ?", req.Email).First(&sa).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("invalid credentials")
		}
		return nil, err
	}

	// Verify password
	if err := bcrypt.CompareHashAndPassword([]byte(sa.PasswordHash), []byte(req.Password)); err != nil {
		return nil, errors.New("invalid credentials")
	}

	// Generate JWT
	claims := jwt.MapClaims{
		"sub":       sa.ID.String(), // AvecAdmin UUID
		"email":     sa.Email,
		"role":      "controlhub",        // Identifies as ControlHub user, not tenant
		"level":     "avec_admin",        // Level for ControlHub super admins
		"user_type": "controlhub_admin",  // Explicit type claim — matches frontend AccountType
		"exp":       time.Now().Add(4 * time.Hour).Unix(), // 4 hours expiry
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	tokenString, err := token.SignedString([]byte(s.cfg.JWTSecret))
	if err != nil {
		return nil, err
	}

	return &AvecAdminLoginResponse{
		Token:    tokenString,
		Email:    sa.Email,
		Role:     "controlhub",
		UserType: "controlhub_admin",
	}, nil
}
