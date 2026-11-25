package auth

import (
	"backend/global"
	"backend/models"
	"errors"
	"os"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

// service is the unexported auth service implementation.
type service struct {
	app *global.App
}

// Compile-time interface check
var _ Service = (*service)(nil)

// Login authenticates a user and returns JWT token.
func (s *service) Login(db *gorm.DB, req *LoginRequest) (*LoginResponse, error) {
	email := req.Email
	if email == "" {
		email = req.Identifier
	}

	var user models.User
	if err := db.Model(&models.User{}).
		Preload("Role.Permissions").
		Where("email = ?", email).
		First(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("invalid email or password")
		}
		return nil, err
	}

	// Verify password
	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(req.Password)); err != nil {
		return nil, errors.New("invalid email or password")
	}

	if !user.IsActive {
		return nil, errors.New("account is inactive")
	}

	// Generate JWT token
	expiresAt := time.Now().Add(24 * time.Hour)
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"sub":       user.ID.String(),
		"user_id":   user.ID.String(),
		"email":     user.Email,
		"role_slug": user.RoleSlug,
		"tenant_id": user.TenantID,
		"exp":       expiresAt.Unix(),
	})

	tokenString, err := token.SignedString([]byte(os.Getenv("JWT_SECRET")))
	if err != nil {
		return nil, err
	}

	// Update last login
	db.Model(&user).Update("last_login_at", time.Now())

	return &LoginResponse{
		Token:     tokenString,
		UserID:    user.ID,
		Email:     user.Email,
		FullName:  user.FirstName + " " + user.LastName,
		RoleSlug:  user.RoleSlug,
		ExpiresAt: expiresAt,
		User:      &user,
	}, nil
}

// Register creates a new user account.
func (s *service) Register(db *gorm.DB, req *RegisterRequest) error {
	// Public sign-up may only join a company that is active: before approval the tenant belongs to
	// the person who was invited, and anyone else registering would be inside it.
	var active int64
	db.Raw(`SELECT COUNT(*) FROM onboarding_requests WHERE tenant_id = ? AND state = 'ACTIVE'`, req.TenantID).Scan(&active)
	if active == 0 {
		return errors.New("registration is not open for this company")
	}

	// Hash password
	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}

	newUser := &models.User{
		Email:        req.Email,
		PasswordHash: string(hashedPassword),
		FirstName:    req.FirstName,
		LastName:     req.LastName,
		TenantID:     req.TenantID,
		RoleSlug:     "user",
		AccountType:  models.AccountTypeStaff,
		IsActive:     true,
		IsVerified:   false,
	}

	if err := db.Create(newUser).Error; err != nil {
		return err
	}

	// Send verification email (via app.Email)
	if s.app.Email != nil {
		// TODO: Implement email sending
	}

	return nil
}

// ValidateToken verifies and decodes JWT token.
func (s *service) ValidateToken(tokenString string) (*Claims, error) {
	token, err := jwt.Parse(tokenString, func(token *jwt.Token) (interface{}, error) {
		return []byte(os.Getenv("JWT_SECRET")), nil
	})

	if err != nil || !token.Valid {
		return nil, errors.New("invalid token")
	}

	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok {
		return nil, errors.New("invalid token claims")
	}

	userID, _ := uuid.Parse(claims["user_id"].(string))
	expiresAt := time.Unix(int64(claims["exp"].(float64)), 0)

	return &Claims{
		UserID:    userID,
		Email:     claims["email"].(string),
		RoleSlug:  claims["role_slug"].(string),
		TenantID:  claims["tenant_id"].(string),
		ExpiresAt: expiresAt,
	}, nil
}

// RefreshToken generates a new token.
func (s *service) RefreshToken(db *gorm.DB, oldToken string) (*LoginResponse, error) {
	claims, err := s.ValidateToken(oldToken)
	if err != nil {
		return nil, err
	}

	var user models.User
	if err := db.Model(&models.User{}).
		Where("id = ?", claims.UserID).
		First(&user).Error; err != nil {
		return nil, err
	}

	expiresAt := time.Now().Add(24 * time.Hour)
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"sub":       user.ID.String(),
		"user_id":   user.ID.String(),
		"email":     user.Email,
		"role_slug": user.RoleSlug,
		"tenant_id": user.TenantID,
		"exp":       expiresAt.Unix(),
	})

	tokenString, err := token.SignedString([]byte(os.Getenv("JWT_SECRET")))
	if err != nil {
		return nil, err
	}

	return &LoginResponse{
		Token:     tokenString,
		UserID:    user.ID,
		Email:     user.Email,
		FullName:  user.FirstName + " " + user.LastName,
		RoleSlug:  user.RoleSlug,
		ExpiresAt: expiresAt,
	}, nil
}

// RequestPasswordReset initiates password reset workflow.
func (s *service) RequestPasswordReset(db *gorm.DB, email string) error {
	// TODO: Implement password reset token generation and email sending
	return nil
}

// ResetPassword completes password reset with token.
func (s *service) ResetPassword(db *gorm.DB, req *PasswordResetRequest) error {
	// TODO: Implement password reset with token verification
	return nil
}
