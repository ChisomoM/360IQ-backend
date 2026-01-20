package db

import (
	"backend/models"
	"fmt"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

// TenantExport for preserving data during migration
type TenantExport struct {
	Name     string
	DBName   string
	Status   string
	Config   string
	Features string
}

// SuperAdminExport for preserving data during migration
type SuperAdminExport struct {
	Email        string
	PasswordHash string
}

// RunMigrations runs auto-migration for all databases
func RunMigrations(logger *zap.SugaredLogger) error {
	logger.Info("Running migrations...")

	// Migrate meta DB
	metaDB := GetMetaDB()
	if err := MigrateDB(metaDB, "meta", logger); err != nil {
		return err
	}

	// Migrate tenant DBs
	for name, tenantDB := range instance.tenantDBs {
		if err := MigrateDB(tenantDB, name, logger); err != nil {
			return err
		}
	}

	logger.Info("All migrations completed successfully")
	return nil
}

// MigrateDB runs migrations for a specific database (Exported)
func MigrateDB(db *gorm.DB, dbType string, logger *zap.SugaredLogger) error {
	logger.Infof("Running migrations for %s database...", dbType)

	if dbType == "meta" {
		// Export existing data
		var tenants []TenantExport
		db.Raw("SELECT name, db_name, status, config, features FROM tenants").Scan(&tenants)

		var superAdmins []SuperAdminExport
		db.Raw("SELECT email, password_hash FROM super_admins").Scan(&superAdmins)

		err := db.AutoMigrate(
			&models.Tenant{},
			&models.SuperAdmin{},
		)

		if err != nil {
			logger.Warnf("Migration failed for meta, dropping tables and recreating: %v", err)
			// Drop tables
			db.Migrator().DropTable(&models.Tenant{}, &models.SuperAdmin{})
			// Migrate again
			err = db.AutoMigrate(
				&models.Tenant{},
				&models.SuperAdmin{},
			)
			if err != nil {
				return fmt.Errorf("migration failed for %s after drop: %w", dbType, err)
			}
			// Import data
			for _, t := range tenants {
				db.Create(&models.Tenant{
					Name:     t.Name,
					DBName:   t.DBName,
					Status:   t.Status,
					Config:   t.Config,
					Features: t.Features,
				})
			}
			for _, s := range superAdmins {
				db.Create(&models.SuperAdmin{
					Email:        s.Email,
					PasswordHash: s.PasswordHash,
				})
			}
		}
	} else {
		// For tenant DBs
		err := db.AutoMigrate(
			&models.User{},
			&models.AuditLog{},
			&models.Role{},
			&models.Permission{},
			&models.Partnership{},
			&models.TeacherSubscription{},
			&models.Blog{},
			&models.Referral{},
			&models.ApprovalRequest{},
			&models.DocumentReview{},
			&models.JoinApplication{},
		)
		if err != nil {
			return fmt.Errorf("migration failed for %s: %w", dbType, err)
		}
	}

	logger.Infof("Migrations completed successfully for %s database", dbType)
	return nil
}
