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

type AuthService struct {
	cfg             *config.Config
	emailService    *EmailService
	uploadService   *UploadService
	approvalService *ApprovalService
	logger          *zap.SugaredLogger
}

func NewAuthService(cfg *config.Config, emailService *EmailService, uploadService *UploadService, approvalService *ApprovalService, logger *zap.SugaredLogger) *AuthService {
	return &AuthService{
		cfg:             cfg,
		emailService:    emailService,
		uploadService:   uploadService,
		approvalService: approvalService,
		logger:          logger,
	}
}

// LoginRequest defines the payload for login
type LoginRequest struct {
	Identifier string `json:"identifier"` // Email or Phone
	Password   string `json:"password"`
}

// LoginResponse defines the response for login
type LoginResponse struct {
	Token string       `json:"token"`
	User  *models.User `json:"user"`
}

// Login authenticates a user by email or phone
func (s *AuthService) Login(db *gorm.DB, req LoginRequest, tenantID string) (*LoginResponse, error) {
	var user models.User

	// Find user by Email
	s.logger.Infof("[AuthService] Attempting login for identifier: %s", req.Identifier)
	err := db.Preload("Role.Permissions").Where("email = ?", req.Identifier).First(&user).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			s.logger.Warnf("[AuthService] User not found for identifier: %s", req.Identifier)
			return nil, errors.New("invalid credentials")
		}
		s.logger.Errorf("[AuthService] Database error during login: %v", err)
		return nil, err
	}

	s.logger.Infof("[AuthService] User found: %s (ID: %v)", user.Email, user.ID)

	// Verify Password
	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(req.Password)); err != nil {
		s.logger.Warnf("[AuthService] Password mismatch for user: %s", user.Email)
		return nil, errors.New("invalid credentials")
	}

	if !user.IsActive {
		s.logger.Warnf("[AuthService] Account inactive for user: %s", user.Email)
		return nil, errors.New("account is inactive")
	}

	s.logger.Infof("[AuthService] Login successful for user: %s", user.Email)

	// Generate Token
	token, err := s.generateJWT(&user, tenantID)
	if err != nil {
		return nil, err
	}

	return &LoginResponse{
		Token: token,
		User:  &user,
	}, nil
}

func (s *AuthService) generateJWT(user *models.User, tenantID string) (string, error) {
	claims := jwt.MapClaims{
		"sub":       user.ID.String(),
		"email":     user.Email,
		"role":      user.Role.Name,
		"level":     user.Role.Level,
		"tenant_id": tenantID,                                  // ✅ Added tenant_id
		"exp":       time.Now().Add(time.Hour * 24 * 7).Unix(), // 7 days
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	return token.SignedString([]byte(s.cfg.JWTSecret))
}
