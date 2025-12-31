package db

import (
	"backend/internal/models"
	"fmt"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

// RunMigrations runs auto-migration for all databases
func RunMigrations(logger *zap.SugaredLogger) error {
	logger.Info("Running migrations...")

	// Migrate meta DB
	metaDB := GetMetaDB()
	if err := migrateDB(metaDB, "meta", logger); err != nil {
		return err
	}

	// Migrate tenant DBs
	for name, tenantDB := range instance.tenantDBs {
		if err := migrateDB(tenantDB, name, logger); err != nil {
			return err
		}
	}

	logger.Info("All migrations completed successfully")
	return nil
}

// migrateDB runs migrations for a specific database
func migrateDB(db *gorm.DB, dbType string, logger *zap.SugaredLogger) error {
	logger.Infof("Running migrations for %s database...", dbType)

	err := db.AutoMigrate(
		// Meta DB models
		&models.Tenant{},
		&models.SuperAdmin{},

		// Tenant DB models
		&models.User{},
		&models.Role{},
		&models.Permission{},
		&models.Partnership{},
		&models.TeacherSubscription{},
		&models.Blog{},
		&models.Referral{},
		&models.ApprovalRequest{},
	)

	if err != nil {
		return fmt.Errorf("migration failed for %s: %w", dbType, err)
	}

	logger.Infof("Migrations completed successfully for %s database", dbType)
	return nil
}
