package services

import (
	"backend/db"
	"backend/models"
	config "backend/pkg"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/google/uuid"

	"go.uber.org/zap"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

type TenantService struct {
	cfg    *config.Config
	logger *zap.SugaredLogger
}

func NewTenantService(cfg *config.Config, logger *zap.SugaredLogger) *TenantService {
	return &TenantService{
		cfg:    cfg,
		logger: logger,
	}
}

// OnboardTenant creates a new tenant and initializes it in the unified database
func (s *TenantService) OnboardTenant(name, tenantID, tenantType, primaryColor, secondaryColor, accentColor, adminEmail, adminPassword, logoURL string) error {
	s.logger.Infof("[OnboardTenant] START — name=%q tenantID=%q type=%q email=%q", name, tenantID, tenantType, adminEmail)

	uDB := db.GetDB() // EXEMPT: ControlHub onboarding — tenants table has no RLS; seed writes use seedTx below

	// 1. Check if tenant already exists
	var existing models.Tenant
	if err := uDB.Where("name = ? OR id = ?", name, tenantID).First(&existing).Error; err == nil {
		return errors.New("tenant already exists")
	}

	// 2. Insert tenant into meta DB
	if tenantType == "" {
		tenantType = "company"
	}
	if primaryColor == "" {
		primaryColor = "#1e5631"
	}
	if secondaryColor == "" {
		secondaryColor = "#febb00"
	}
	if accentColor == "" {
		accentColor = "#172E70"
	}

	// Validate hex color format to prevent injection
	hexRegex := regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	if !hexRegex.MatchString(primaryColor) {
		primaryColor = "#1e5631"
	}
	if !hexRegex.MatchString(secondaryColor) {
		secondaryColor = "#febb00"
	}
	if !hexRegex.MatchString(accentColor) {
		accentColor = "#172E70"
	}

	initialConfig, err := json.Marshal(models.TenantConfig{
		Branding: models.TenantBranding{
			PrimaryColor:   primaryColor,
			SecondaryColor: secondaryColor,
			AccentColor:    accentColor,
			ShortName:      name,
			LongName:       name,
			LogoURL:        logoURL,
		},
	})
	if err != nil {
		initialConfig = []byte("{}")
	}

	// Parse tenantID string back to UUID
	tID, err := uuid.Parse(tenantID)
	if err != nil {
		return fmt.Errorf("invalid tenant ID format: %w", err)
	}

	tenant := models.Tenant{
		BaseModel: models.BaseModel{ID: tID}, // Explicitly set ID to match the data ID
		Name:      name,
		Status:    "active",
		Type:      tenantType,
		Config:    string(initialConfig),
		Features:  "{}",
	}
	if err := uDB.Create(&tenant).Error; err != nil {
		return fmt.Errorf("failed to save tenant: %w", err)
	}

	// Open a transaction for all seed writes (roles, permissions, users, departments).
	seedTx := uDB.Begin()
	if seedTx.Error != nil {
		return fmt.Errorf("failed to begin seed transaction: %w", seedTx.Error)
	}
	seedCommitted := false
	defer func() {
		if !seedCommitted {
			seedTx.Rollback()
		}
	}()

	// 2.5 Mark onboarding ACTIVE immediately — direct ControlHub provisioning is
	// platform-admin initiated, so it skips the review pipeline. Without this row
	// the OnboardingGate blocks every API call for the new tenant.
	now := time.Now()
	onboardingReq := models.OnboardingRequest{
		TenantID:           tenantID,
		CompanyName:        name,
		CompanyType:        tenantType,
		RegistrationNumber: "CONTROLHUB-DIRECT",
		Location:           "Not specified",
		District:           "Not specified",
		Province:           "Not specified",
		ContactEmail:       adminEmail,
		ContactPhone:       "Not specified",
		State:              "ACTIVE",
		SubmittedAt:        &now,
		ReviewedAt:         &now,
	}
	onboardingReq.ID = uuid.New()
	if err := uDB.Create(&onboardingReq).Error; err != nil {
		return fmt.Errorf("failed to activate tenant onboarding: %w", err)
	}

	// 3. Seed default roles/permissions in unified database for this tenant
	s.logger.Infof("[OnboardTenant] Step 3 — seeding tenant data: %s", tenantID)
	if err := db.SeedTenantDB(seedTx, tenantID, s.cfg, s.logger); err != nil {
		s.logger.Errorf("[OnboardTenant] Step 3 FAILED — seed: %v", err)
		return fmt.Errorf("failed to seed new tenant: %w", err)
	}

	// Seed RBAC system roles (super_admin, admin, user) for this tenant.
	// No demo admin — the real admin is created below with the provided credentials.
	// Non-fatal: use a savepoint so a failure does not abort the transaction.
	// A tenant without roles and grants is unusable, so a failure here fails the whole onboarding and
	// removes what was created, instead of leaving a tenant nobody can log in to.
	if err := db.SeedRBACRedesign(seedTx, tenantID, s.cfg, s.logger, false); err != nil {
		s.logger.Errorf("[OnboardTenant] RBAC seed FAILED for %s: %v", tenantID, err)
		seedTx.Rollback()
		seedCommitted = true // already rolled back
		uDB.Unscoped().Where("tenant_id = ?", tenantID).Delete(&models.OnboardingRequest{})
		uDB.Unscoped().Where("id = ?", tenant.ID).Delete(&models.Tenant{})
		return fmt.Errorf("failed to set up roles and permissions for the new tenant: %w", err)
	}

	// 3.5 Create Default Departments: Finance, HR, Procurement.
	// Each department is wrapped in its own savepoint so one failure does not
	// poison the transaction for the remaining departments.
	s.logger.Infof("[OnboardTenant] Step 3.5 — creating default departments for %s", tenantID)
	defaultDepts := []models.Department{
		{TenantID: tenantID, Name: "Finance", Code: "FIN", Description: "Finance and Accounting Department", IsActive: true},
		{TenantID: tenantID, Name: "Human Resources", Code: "HR", Description: "Human Resources Department", IsActive: true},
		{TenantID: tenantID, Name: "Procurement", Code: "PROC", Description: "Procurement and Supply Chain", IsActive: true},
	}
	for _, dept := range defaultDepts {
		sp := "before_dept_" + dept.Code
		seedTx.SavePoint(sp)
		if err := seedTx.Create(&dept).Error; err != nil {
			seedTx.RollbackTo(sp)
			s.logger.Warnf("[OnboardTenant] Failed to create department %s: %v", dept.Name, err)
		}
	}

	// Seed Dashboard Cards (requires departments to exist for visibility rules).
	seedTx.SavePoint("before_dashboard_seed")
	if err := db.SeedDashboardCards(seedTx, tenantID, s.logger); err != nil {
		seedTx.RollbackTo("before_dashboard_seed")
		s.logger.Warnf("[OnboardTenant] Dashboard seed warning for %s: %v", tenantID, err)
	}

	// 4. Create the tenant admin with the provided credentials
	if adminEmail != "" && adminPassword != "" {
		s.logger.Infof("[OnboardTenant] Creating admin user — email: %s, tenant: %s", adminEmail, tenantID)

		hash, err := bcrypt.GenerateFromPassword([]byte(adminPassword), bcrypt.DefaultCost)
		if err != nil {
			return fmt.Errorf("failed to hash admin password: %w", err)
		}

		adminUser := models.User{
			TenantID:     tenantID,
			Email:        adminEmail,
			PasswordHash: string(hash),
			FirstName:    "System",
			LastName:     "Administrator",
			RoleSlug:     "super_admin",
			AccountType:  models.AccountTypeAdmin,
			IsActive:     true,
			IsVerified:   true,
		}
		if err := seedTx.Create(&adminUser).Error; err != nil {
			s.logger.Errorf("[OnboardTenant] Failed to create admin user for tenant %s: %v", tenantID, err)
			return fmt.Errorf("failed to create admin user: %w", err)
		}
	}

	if err := seedTx.Commit().Error; err != nil {
		return fmt.Errorf("failed to commit seed transaction: %w", err)
	}
	seedCommitted = true

	s.logger.Infof("[OnboardTenant] COMPLETE — tenant %q (%s) fully provisioned", name, tenantID)
	return nil
}

// UpdateBranding updates tenant visual settings
func (s *TenantService) UpdateBranding(tenantID string, branding models.TenantBranding) error {
	uDB := db.GetDB() // EXEMPT: tenants table has no RLS; branding is stored in the tenants row
	var tenant models.Tenant
	if err := uDB.Where("id::text = ? OR LOWER(name) = LOWER(?)", tenantID, tenantID).First(&tenant).Error; err != nil {
		return err
	}

	var config models.TenantConfig
	json.Unmarshal([]byte(tenant.Config), &config)
	config.Branding = branding

	configJSON, _ := json.Marshal(config)
	return uDB.Model(&tenant).Update("config", string(configJSON)).Error
}

// GetBranding returns tenant visual settings
func (s *TenantService) GetBranding(tenantID string) (*models.TenantBranding, error) {
	uDB := db.GetDB() // EXEMPT: tenants table has no RLS
	var tenant models.Tenant
	if err := uDB.Where("id::text = ? OR LOWER(name) = LOWER(?)", tenantID, tenantID).First(&tenant).Error; err != nil {
		return nil, err
	}

	var config models.TenantConfig
	if err := json.Unmarshal([]byte(tenant.Config), &config); err != nil {
		// Fallback to default
		return &models.TenantBranding{LongName: tenant.Name}, nil
	}

	return &config.Branding, nil
}

// UpdateBrandingLogo updates the tenant's logo URL
func (s *TenantService) UpdateBrandingLogo(tenantID string, logoURL string) error {
	uDB := db.GetDB() // EXEMPT: tenants table has no RLS
	var tenant models.Tenant
	if err := uDB.Where("id::text = ? OR LOWER(name) = LOWER(?)", tenantID, tenantID).First(&tenant).Error; err != nil {
		return err
	}

	var config models.TenantConfig
	json.Unmarshal([]byte(tenant.Config), &config)
	config.Branding.LogoURL = logoURL

	configJSON, _ := json.Marshal(config)
	return uDB.Model(&tenant).Update("config", string(configJSON)).Error
}

// GetConfig returns complete tenant configuration (branding + settings)
func (s *TenantService) GetConfig(tenantID string) (*models.TenantConfig, error) {
	uDB := db.GetDB() // EXEMPT: tenants table has no RLS
	var tenant models.Tenant
	if err := uDB.Where("id::text = ? OR LOWER(name) = LOWER(?)", tenantID, tenantID).First(&tenant).Error; err != nil {
		return nil, err
	}

	var config models.TenantConfig
	if err := json.Unmarshal([]byte(tenant.Config), &config); err != nil {
		// Fallback to default config with tenant name
		config = models.TenantConfig{
			Branding: models.TenantBranding{
				LongName: tenant.Name,
			},
		}
	}

	return &config, nil
}

// =============== ControlHub Service Methods ===============

// ListClients returns all clients (tenants) from meta DB
func (s *TenantService) ListClients(uDB *gorm.DB) ([]models.Tenant, error) {
	var tenants []models.Tenant
	if err := uDB.Order("created_at DESC").Find(&tenants).Error; err != nil {
		return nil, err
	}
	return tenants, nil
}

// GetClient returns a single client by ID
func (s *TenantService) GetClient(uDB *gorm.DB, id string) (*models.Tenant, error) {
	var tenant models.Tenant
	if err := uDB.First(&tenant, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("client not found")
		}
		return nil, err
	}
	return &tenant, nil
}

// GetSettings returns client settings
func (s *TenantService) GetSettings(uDB *gorm.DB, id string) (*models.TenantSettings, error) {
	var tenant models.Tenant
	if err := uDB.First(&tenant, "id = ?", id).Error; err != nil {
		return nil, err
	}

	var config models.TenantConfig
	if err := json.Unmarshal([]byte(tenant.Config), &config); err != nil {
		// Fallback to default settings
		return &models.TenantSettings{}, nil
	}
	return &config.Settings, nil
}

// UpdateClientSettings updates client settings
func (s *TenantService) UpdateClientSettings(uDB *gorm.DB, id string, settings models.TenantSettings) error {
	var tenant models.Tenant
	if err := uDB.First(&tenant, "id = ?", id).Error; err != nil {
		return err
	}

	var config models.TenantConfig
	if err := json.Unmarshal([]byte(tenant.Config), &config); err != nil {
		// If config was empty or invalid, create new
		config = models.TenantConfig{}
	}
	config.Settings = settings

	configJSON, _ := json.Marshal(config)
	return uDB.Model(&tenant).Update("config", string(configJSON)).Error
}

// GetClientAdmins returns all admin users for a tenant from the unified database
func (s *TenantService) GetClientAdmins(uDB *gorm.DB, tenantID string) ([]models.User, error) {
	var admins []models.User
	if err := uDB.Where("tenant_id = ? AND (role_slug IN ? OR account_type = ?)",
		tenantID, []string{"super_admin", "admin"}, "admin").
		Find(&admins).Error; err != nil {
		return nil, err
	}
	return admins, nil
}

// CreateClientAdmin creates a new admin user in the tenant's partition of the unified database
func (s *TenantService) CreateClientAdmin(uDB *gorm.DB, tenantID, firstName, lastName, email, password, roleSlug string) (*models.User, error) {
	if roleSlug != "super_admin" && roleSlug != "admin" {
		roleSlug = "super_admin"
	}

	// Hash password
	hashed, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return nil, err
	}

	user := &models.User{
		TenantID:     tenantID,
		Email:        email,
		FirstName:    firstName,
		LastName:     lastName,
		PasswordHash: string(hashed),
		RoleSlug:     roleSlug,
		AccountType:  models.AccountTypeAdmin,
		IsActive:     true,
		IsVerified:   true,
	}

	// Verify role slug is valid
	var role models.Role
	if err := uDB.Where("tenant_id = ? AND slug = ?", tenantID, roleSlug).First(&role).Error; err != nil {
		return nil, errors.New("role not found for slug: " + roleSlug)
	}

	if err := uDB.Create(user).Error; err != nil {
		return nil, err
	}

	return user, nil
}
