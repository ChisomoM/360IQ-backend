package db

import (
	"backend/internal/models"
	config "backend/pkg"
	"strings"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

// Seed populates the database with initial data
func Seed(cfg *config.Config, logger *zap.SugaredLogger) error {
	logger.Info("Seeding databases...")

	// Seed meta DB
	metaDB := GetMetaDB()
	if err := seedMetaDB(metaDB, cfg, logger); err != nil {
		return err
	}

	// Seed tenant DBs
	for name, tenantDB := range instance.tenantDBs {
		if err := seedTenantDB(tenantDB, name, cfg, logger); err != nil {
			return err
		}
	}

	logger.Info("Seeding completed successfully")
	return nil
}

// seedMetaDB seeds the meta database
func seedMetaDB(db *gorm.DB, cfg *config.Config, logger *zap.SugaredLogger) error {
	var count int64
	db.Model(&models.Tenant{}).Count(&count)
	if count > 0 {
		logger.Info("Meta DB already seeded, skipping.")
		return nil
	}

	// Example: Seed initial tenant
	tenant := models.Tenant{
		Name:   strings.ToUpper(strings.Split(cfg.DefaultTenantID, "-")[0]), // e.g. "zute-tenant" -> "ZUTE"
		DBName: cfg.DefaultTenantID,
		Status: "active",
		Config: "{}",
	}
	if err := db.FirstOrCreate(&tenant, models.Tenant{Name: strings.ToUpper(strings.Split(cfg.DefaultTenantID, "_")[0])}).Error; err != nil {
		logger.Errorf("Failed to seed tenant: %v", err)
		return err
	}
	logger.Info("Seeded meta DB")
	return nil
}

// seedTenantDB seeds a tenant database
func seedTenantDB(db *gorm.DB, name string, cfg *config.Config, logger *zap.SugaredLogger) error {
	var count int64
	db.Model(&models.User{}).Count(&count)
	if count > 0 {
		logger.Infof("Tenant DB %s already seeded, skipping.", name)
		return nil
	}

	// Seed initial user for Default Tenant
	if name == cfg.DefaultTenantID {
		// Create Admin Role
		adminRole := models.Role{
			Name:        "admin",
			Description: "Administrator with full access",
		}
		if err := db.FirstOrCreate(&adminRole, models.Role{Name: "admin"}).Error; err != nil {
			logger.Errorf("Failed to seed admin role for %s: %v", name, err)
			return err
		}

		user := models.User{
			Email:        "admin@zute.zm",
			PasswordHash: "$2a$12$R9h/cIPz0gi.URNNXRkhWOP.W.wgry8zJkQ.0t3w/X/1.1/1.1", // "password" (bcrypt)
			RoleID:       adminRole.ID,
			IsActive:     true,
		}
		if err := db.Create(&user).Error; err != nil {
			logger.Errorf("Failed to seed user for %s: %v", name, err)
			return err
		}
	}
	logger.Infof("Seeded tenant DB: %s", name)
	return nil
}
