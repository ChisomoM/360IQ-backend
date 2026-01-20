package services

import (
	"backend/db"
	"backend/models"
	config "backend/pkg"
	"encoding/json"
	"errors"
	"fmt"

	"go.uber.org/zap"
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
func (s *TenantService) OnboardTenant(name, dbName, adminEmail, adminPassword string) error {
	metaDB := db.GetMetaDB()

	// 1. Check if tenant already exists in meta
	var existing models.Tenant
	if err := metaDB.Where("name = ? OR db_name = ?", name, dbName).First(&existing).Error; err == nil {
		return errors.New("tenant already exists in meta database")
	}

	// 2. Create the Database in Postgres
	// We use the metaDB to execute RAW SQL since it's connected to 'postgres' usually or meta.
	// Actually, to create a DB we should connect to 'postgres' system DB.
	// But in this dev setup, metaDB might have permissions.
	// Let's try creating it via metaDB first.
	s.logger.Infof("Creating database: %s", dbName)
	if err := metaDB.Exec(fmt.Sprintf("CREATE DATABASE %s", dbName)).Error; err != nil {
		s.logger.Errorf("Failed to create database %s: %v", dbName, err)
		return fmt.Errorf("failed to create database: %w", err)
	}

	// 3. Register info in Meta DB
	tenant := models.Tenant{
		Name:     name,
		DBName:   dbName,
		Status:   "active",
		Config:   "{}",
		Features: "{}",
	}
	if err := metaDB.Create(&tenant).Error; err != nil {
		return fmt.Errorf("failed to save tenant to meta: %w", err)
	}

	// 4. Register connection in db.Manager
	dsn := fmt.Sprintf("host=%s user=%s password=%s dbname=%s port=%s sslmode=disable TimeZone=Africa/Lusaka",
		s.cfg.DBHost, s.cfg.DBUsername, s.cfg.DBPassword, dbName, s.cfg.DBPort)

	if err := db.RegisterTenantDB(dbName, dsn, s.logger); err != nil {
		return fmt.Errorf("failed to register new tenant connection: %w", err)
	}

	tenantDB := db.GetTenantDB(dbName)

	// 5. Run Migrations
	if err := db.MigrateDB(tenantDB, dbName, s.logger); err != nil {
		return fmt.Errorf("failed to migrate new tenant: %w", err)
	}

	// 6. Seed default roles/permissions
	if err := db.SeedTenantDB(tenantDB, dbName, s.cfg, s.logger); err != nil {
		return fmt.Errorf("failed to seed new tenant: %w", err)
	}

	// 7. (Optional) Create custom admin user if provided
	// Already part of SeedTenantDB usually, but we could customize it here.

	s.logger.Infof("Successfully onboarded tenant: %s", name)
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
