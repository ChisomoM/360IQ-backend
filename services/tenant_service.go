package services

import (
	"backend/db"
	"backend/models"
	config "backend/pkg"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"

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

// OnboardTenant creates a new tenant database and initializes it
func (s *TenantService) OnboardTenant(name, dbName, tenantType, primaryColor, adminEmail, adminPassword string) error {
	s.logger.Infof("[OnboardTenant] START — name=%q dbName=%q type=%q email=%q", name, dbName, tenantType, adminEmail)

	// Validate db_name: alphanumeric + underscore only (prevent SQL injection)
	if !regexp.MustCompile(`^[a-z0-9_]+$`).MatchString(dbName) {
		return fmt.Errorf("invalid database name: %s (must contain only lowercase alphanumeric and underscores)", dbName)
	}

	metaDB := db.GetMetaDB()

	// 1. Check if tenant already exists in meta
	var existing models.Tenant
	if err := metaDB.Where("name = ? OR db_name = ?", name, dbName).First(&existing).Error; err == nil {
		return errors.New("tenant already exists in meta database")
	}

	// 2. Create the Database in Postgres
	s.logger.Infof("[OnboardTenant] Step 2 — creating database: %s", dbName)
	if err := metaDB.Exec(fmt.Sprintf("CREATE DATABASE %s", dbName)).Error; err != nil {
		s.logger.Errorf("[OnboardTenant] Step 2 FAILED — create database %s: %v", dbName, err)
		return fmt.Errorf("failed to create database: %w", err)
	}

	// 3. Register info in Meta DB
	if tenantType == "" {
		tenantType = "company"
	}
	if primaryColor == "" {
		primaryColor = "#1e5631"
	}

	// Validate hex color format to prevent injection
	if !regexp.MustCompile(`^#[0-9a-fA-F]{6}$`).MatchString(primaryColor) {
		primaryColor = "#1e5631"
	}

	initialConfig, err := json.Marshal(models.TenantConfig{
		Branding: models.TenantBranding{
			PrimaryColor: primaryColor,
			ShortName:    name,
			LongName:     name,
		},
	})
	if err != nil {
		initialConfig = []byte("{}")
	}

	tenant := models.Tenant{
		Name:     name,
		DBName:   dbName,
		Status:   "active",
		Type:     tenantType,
		Config:   string(initialConfig),
		Features: "{}",
	}
	if err := metaDB.Create(&tenant).Error; err != nil {
		return fmt.Errorf("failed to save tenant to meta: %w", err)
	}

	// 4. Register connection in db.Manager
	s.logger.Infof("[OnboardTenant] Step 4 — registering DB connection for: %s", dbName)
	dsn := fmt.Sprintf("host=%s user=%s password=%s dbname=%s port=%s sslmode=disable TimeZone=Africa/Lusaka",
		s.cfg.DBHost, s.cfg.DBUsername, s.cfg.DBPassword, dbName, s.cfg.DBPort)

	if err := db.RegisterTenantDB(dbName, dsn, s.logger); err != nil {
		s.logger.Errorf("[OnboardTenant] Step 4 FAILED — register tenant DB: %v", err)
		return fmt.Errorf("failed to register new tenant connection: %w", err)
	}

	tenantDB := db.GetTenantDB(dbName)
	if tenantDB == nil {
		s.logger.Errorf("[OnboardTenant] Step 4 FAILED — GetTenantDB returned nil for: %s", dbName)
		return fmt.Errorf("tenant DB is nil after registration: %s", dbName)
	}

	// 5. Run Migrations
	s.logger.Infof("[OnboardTenant] Step 5 — running migrations for: %s", dbName)
	if err := db.MigrateDB(tenantDB, dbName, s.logger); err != nil {
		s.logger.Errorf("[OnboardTenant] Step 5 FAILED — migrations: %v", err)
		return fmt.Errorf("failed to migrate new tenant: %w", err)
	}

	// 6. Seed default roles/permissions
	s.logger.Infof("[OnboardTenant] Step 6 — seeding tenant DB: %s", dbName)
	if err := db.SeedTenantDB(tenantDB, dbName, s.cfg, s.logger); err != nil {
		s.logger.Errorf("[OnboardTenant] Step 6 FAILED — seed: %v", err)
		return fmt.Errorf("failed to seed new tenant: %w", err)
	}

	// 7. Replace the default seeded admin user with the provided credentials
	if adminEmail != "" && adminPassword != "" {
		s.logger.Infof("[OnboardTenant] Updating admin credentials — email: %s, tenant: %s", adminEmail, dbName)

		hash, err := bcrypt.GenerateFromPassword([]byte(adminPassword), bcrypt.DefaultCost)
		if err != nil {
			return fmt.Errorf("failed to hash admin password: %w", err)
		}

		// GORM v2: must fetch the record first so Model() has a real primary key.
		// Passing an empty struct results in an extra WHERE id='00000...' condition that matches nothing.
		var adminUser models.User
		if err := tenantDB.Where("email = ?", "admin@unidims.com").First(&adminUser).Error; err != nil {
			s.logger.Errorf("[OnboardTenant] Could not find seeded admin user in tenant DB %s: %v", dbName, err)
			return fmt.Errorf("failed to find seeded admin user: %w", err)
		}

		s.logger.Infof("[OnboardTenant] Found seeded admin user ID: %s — applying new credentials", adminUser.ID)

		if err := tenantDB.Model(&adminUser).Updates(map[string]interface{}{
			"email":         adminEmail,
			"password_hash": string(hash),
			"first_name":    "Admin",
			"last_name":     "User",
		}).Error; err != nil {
			s.logger.Errorf("[OnboardTenant] Failed to update admin credentials for tenant %s: %v", dbName, err)
			return fmt.Errorf("failed to update admin credentials: %w", err)
		}

		// Verify the update actually changed the email
		var check models.User
		tenantDB.Where("id = ?", adminUser.ID).First(&check)
		s.logger.Infof("[OnboardTenant] Post-update check — email in DB: %s", check.Email)
	}

	s.logger.Infof("[OnboardTenant] COMPLETE — tenant %q (%s) fully provisioned", name, dbName)
	return nil
}

// UpdateBranding updates tenant visual settings
func (s *TenantService) UpdateBranding(tenantID string, branding models.TenantBranding) error {
	metaDB := db.GetMetaDB()
	var tenant models.Tenant
	if err := metaDB.Where("db_name = ?", tenantID).First(&tenant).Error; err != nil {
		return err
	}

	var config models.TenantConfig
	json.Unmarshal([]byte(tenant.Config), &config)
	config.Branding = branding

	configJSON, _ := json.Marshal(config)
	return metaDB.Model(&tenant).Update("config", string(configJSON)).Error
}

// GetBranding returns tenant visual settings
func (s *TenantService) GetBranding(tenantID string) (*models.TenantBranding, error) {
	metaDB := db.GetMetaDB()
	var tenant models.Tenant
	if err := metaDB.Where("db_name = ?", tenantID).First(&tenant).Error; err != nil {
		return nil, err
	}

	var config models.TenantConfig
	if err := json.Unmarshal([]byte(tenant.Config), &config); err != nil {
		// Fallback to default
		return &models.TenantBranding{LongName: tenant.Name}, nil
	}

	return &config.Branding, nil
}

// GetConfig returns complete tenant configuration (branding + settings)
func (s *TenantService) GetConfig(tenantID string) (*models.TenantConfig, error) {
	metaDB := db.GetMetaDB()
	var tenant models.Tenant
	if err := metaDB.Where("db_name = ?", tenantID).First(&tenant).Error; err != nil {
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
func (s *TenantService) ListClients(metaDB *gorm.DB) ([]models.Tenant, error) {
	var tenants []models.Tenant
	if err := metaDB.Order("created_at DESC").Find(&tenants).Error; err != nil {
		return nil, err
	}
	return tenants, nil
}

// GetClient returns a single client by ID
func (s *TenantService) GetClient(metaDB *gorm.DB, id string) (*models.Tenant, error) {
	var tenant models.Tenant
	if err := metaDB.First(&tenant, "id = ?", id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errors.New("client not found")
		}
		return nil, err
	}
	return &tenant, nil
}

// GetSettings returns client settings
func (s *TenantService) GetSettings(metaDB *gorm.DB, id string) (*models.TenantSettings, error) {
	var tenant models.Tenant
	if err := metaDB.First(&tenant, "id = ?", id).Error; err != nil {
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
func (s *TenantService) UpdateClientSettings(metaDB *gorm.DB, id string, settings models.TenantSettings) error {
	var tenant models.Tenant
	if err := metaDB.First(&tenant, "id = ?", id).Error; err != nil {
		return err
	}

	var config models.TenantConfig
	if err := json.Unmarshal([]byte(tenant.Config), &config); err != nil {
		// If config was empty or invalid, create new
		config = models.TenantConfig{}
	}
	config.Settings = settings

	configJSON, _ := json.Marshal(config)
	return metaDB.Model(&tenant).Update("config", string(configJSON)).Error
}
