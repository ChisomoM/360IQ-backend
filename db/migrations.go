package db

import (
	"backend/models"
	"fmt"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// DepartmentMigration mirrors departments table without associations to avoid circular FK creation during bootstrap
type DepartmentMigration struct {
	models.BaseModel
	TenantID     string     `gorm:"index;not null"`
	Name         string     `gorm:"index;not null"`
	Code         string     `gorm:"index;not null"`
	Description  string     `gorm:"type:text"`
	ParentDeptID *uuid.UUID `gorm:"type:uuid;index"`
	HeadOfDeptID *uuid.UUID `gorm:"type:uuid;index"`
	IsActive     bool       `gorm:"default:true;index"`
}

func (DepartmentMigration) TableName() string {
	return "departments"
}

// UserMigration mirrors users table without associations to avoid circular FK creation during bootstrap
type UserMigration struct {
	models.BaseModel
	Email        string             `gorm:"uniqueIndex;not null"`
	PasswordHash string             `gorm:"not null"`
	AccountType  models.AccountType `gorm:"default:'staff';index"`
	FirstName    string
	LastName     string
	RoleID       uuid.UUID  `gorm:"type:uuid;index"`
	StaffNumber  string     `gorm:"index"`
	DepartmentID *uuid.UUID `gorm:"type:uuid;index"`
	Position     string

	IsActive        bool   `gorm:"default:true;index"`
	IsVerified      bool   `gorm:"default:false"`
	AssignedRegions string `gorm:"type:jsonb"`
	MyReferralCode  string
	LastLoginAt     *time.Time

	NRC           string
	ContactNumber string `gorm:"index"`
	School        string
	District      string `gorm:"index"`
	Province      string
	POBox         string
	Gender        string    `gorm:"index"`
	DateOfBirth   time.Time `gorm:"index"`

	TSManNo          string `gorm:"index"`
	EmploymentNo     string
	SalaryScale      string
	PreviousUnion    string
	PayPoint         string
	PayPointDistrict string

	ApplicationDate  time.Time
	ReasonForJoining string

	NRCFront           string
	NRCBack            string
	ApplicantSignature string
}

func (UserMigration) TableName() string {
	return "users"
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
		// Skip if this is actually the meta DB connection (avoid double migration)
		// We check by name since connections might be different instances
		if name == "meta" {
			continue
		}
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
		err := db.AutoMigrate(
			&models.Tenant{},
			&models.SuperAdmin{},
		)
		if err != nil {
			return fmt.Errorf("non-destructive migration failed for %s: %w", dbType, err)
		}
	} else {
		// For tenant DBs we use staged migration to avoid circular FK bootstrap issues
		logger.Infof("Running staged migrations for %s database...", dbType)

		if err := db.AutoMigrate(&models.Role{}, &models.Permission{}); err != nil {
			return fmt.Errorf("failed to create Role/Permission tables for %s: %w", dbType, err)
		}

		if err := db.AutoMigrate(&DepartmentMigration{}, &UserMigration{}); err != nil {
			return fmt.Errorf("failed to create bootstrap Department/User tables for %s: %w", dbType, err)
		}

		// Drop deprecated legacy unique indexes — NRC and referral codes are not used in UNIDIMS
		for _, idx := range []string{"idx_users_nrc", "idx_users_my_referral_code"} {
			if err := db.Exec("DROP INDEX IF EXISTS " + idx).Error; err != nil {
				logger.Warnf("Could not drop deprecated index %s for %s: %v", idx, dbType, err)
			}
		}

		if err := db.AutoMigrate(
			&models.Document{},
			&models.DocumentVersion{},
			&models.DocumentAccessLog{},
			&models.DocumentWorkflow{},
			&models.WorkflowStep{},
			&models.AuditLog{},
			&models.Partnership{},
			&models.TeacherSubscription{},
			&models.Blog{},
			&models.Referral{},
			&models.ApprovalRequest{},
			&models.DocumentReview{},
			&models.DocumentCategory{},
			&models.Payment{},
			&models.SignatureRequest{},
			// HR Module
			&models.StaffProfile{},
			&models.LeaveRequest{},
			&models.StaffApplication{},
		); err != nil {
			return fmt.Errorf("failed to create remaining tables for %s: %w", dbType, err)
		}

		logger.Infof("Adding foreign key constraints for %s...", dbType)
		if err := addConstraintIfMissing(
			db,
			&DepartmentMigration{},
			"fk_departments_head_of_dept",
			`ALTER TABLE departments ADD CONSTRAINT fk_departments_head_of_dept FOREIGN KEY (head_of_dept_id) REFERENCES users(id) ON DELETE SET NULL`,
		); err != nil {
			return fmt.Errorf("failed to ensure departments head_of_dept FK for %s: %w", dbType, err)
		}

		if err := addConstraintIfMissing(
			db,
			&DepartmentMigration{},
			"fk_departments_child_depts",
			`ALTER TABLE departments ADD CONSTRAINT fk_departments_child_depts FOREIGN KEY (parent_dept_id) REFERENCES departments(id)`,
		); err != nil {
			return fmt.Errorf("failed to ensure departments parent_dept FK for %s: %w", dbType, err)
		}

		if err := addConstraintIfMissing(
			db,
			&UserMigration{},
			"fk_users_department",
			`ALTER TABLE users ADD CONSTRAINT fk_users_department FOREIGN KEY (department_id) REFERENCES departments(id) ON DELETE SET NULL`,
		); err != nil {
			return fmt.Errorf("failed to ensure users department FK for %s: %w", dbType, err)
		}

		if err := addConstraintIfMissing(
			db,
			&UserMigration{},
			"fk_users_role",
			`ALTER TABLE users ADD CONSTRAINT fk_users_role FOREIGN KEY (role_id) REFERENCES roles(id)`,
		); err != nil {
			return fmt.Errorf("failed to ensure users role FK for %s: %w", dbType, err)
		}

		// Ensure staff_profiles.user_id is nullable (supports offline/no-account profiles).
		// DROP NOT NULL is a no-op in PostgreSQL when the column is already nullable.
		if db.Migrator().HasTable("staff_profiles") {
			if err := db.Exec(`ALTER TABLE staff_profiles ALTER COLUMN user_id DROP NOT NULL`).Error; err != nil {
				logger.Warnf("Could not drop NOT NULL on staff_profiles.user_id (may already be nullable): %v", err)
			}
		}
	}

	logger.Infof("Migrations completed successfully for %s database", dbType)
	return nil
}

func addConstraintIfMissing(db *gorm.DB, model interface{}, constraintName string, sql string) error {
	if db.Migrator().HasConstraint(model, constraintName) {
		return nil
	}

	if err := db.Exec(sql).Error; err != nil {
		return err
	}

	return nil
}
