package services

import (
	"backend/models"
	config "backend/pkg"
	"errors"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"go.uber.org/zap"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

type IQ360AdminService struct {
	cfg    *config.Config
	logger *zap.SugaredLogger
}

type IQ360AdminLoginRequest struct {
	Email    string `json:"email" binding:"required"`
	Password string `json:"password" binding:"required"`
}

type IQ360AdminLoginResponse struct {
	Token    string `json:"token"`
	Email    string `json:"email"`
	Role     string `json:"role"`
	UserType string `json:"user_type"` // Always "controlhub_admin" — mirrors frontend AccountType
}

// NewIQ360AdminService creates a new IQ360AdminService instance
func NewIQ360AdminService(cfg *config.Config, logger *zap.SugaredLogger) *IQ360AdminService {
	return &IQ360AdminService{
		cfg:    cfg,
		logger: logger,
	}
}

// LoginIQ360Admin validates email/password against the IQ360Admin table and returns JWT
func (s *IQ360AdminService) LoginIQ360Admin(db *gorm.DB, req IQ360AdminLoginRequest) (*IQ360AdminLoginResponse, error) {
	var sa models.IQ360Admin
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
		"sub":       sa.ID.String(), // IQ360Admin UUID
		"email":     sa.Email,
		"role":      "controlhub",                         // Identifies as ControlHub user, not tenant
		"level":     "360iq_admin",                        // Level for ControlHub super admins
		"user_type": "controlhub_admin",                   // Explicit type claim — matches frontend AccountType
		"exp":       time.Now().Add(4 * time.Hour).Unix(), // 4 hours expiry
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	tokenString, err := token.SignedString([]byte(s.cfg.JWTSecret))
	if err != nil {
		return nil, err
	}

	return &IQ360AdminLoginResponse{
		Token:    tokenString,
		Email:    sa.Email,
		Role:     "controlhub",
		UserType: "controlhub_admin",
	}, nil
}
