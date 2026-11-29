package db

import (
	"backend/models"
	config "backend/pkg"

	"encoding/json"
	"fmt"
	"strings"

	// "time"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

// Seed populates the database with initial data.
// migrationDB must be a connection backed by the migration role (BYPASSRLS) so
// that seed writes are not blocked by RLS policies that fire before they are populated.
func Seed(migrationDB *gorm.DB, cfg *config.Config, logger *zap.SugaredLogger) error {
	logger.Info("Seeding database...")

	db := migrationDB

	// Seed default IQ360Admin user
	if err := seedIQ360Admin(db, cfg, logger); err != nil {
		logger.Errorf("Failed to seed IQ360Admin: %v", err)
		return err
	}

	// If no default tenant is configured, skip tenant-specific seeding
	// Tenants will be created via ControlHub dashboard
	if cfg.DefaultTenantID == "" {
		logger.Info("No default tenant configured. Tenants will be created via ControlHub dashboard.")
		return nil
	}

	// Seed tenant-specific data (roles, permissions, organizational structure)
	tenantID := cfg.DefaultTenantID

	// The tenant row must exist before roles and grants reference it.
	if id, err := uuid.Parse(tenantID); err == nil {
		if err := seedDefaultTenant(db, id, logger); err != nil {
			return err
		}
	}
	if err := SeedTenantDB(db, tenantID, cfg, logger); err != nil {
		return err
	}

	// Seed RBAC redesign (3 system roles + 28 permissions).
	// The default tenant is the only one that gets the demo admin account.
	if _, err := uuid.Parse(tenantID); err != nil && rolePermissionTenantType(db) == "uuid" {
		// role_permissions.tenant_id is a uuid on the migrated schema, so a slug such as "dims" cannot be stored
		// there. Fail clearly: seeding is a development/staging step, so startup continues with this error logged.
		return fmt.Errorf("DEFAULT_TENANT_ID %q is not a uuid, and role grants cannot be stored for a non-uuid tenant on this schema: set DEFAULT_TENANT_ID to a uuid (or leave it empty to skip seeding)", tenantID)
	} else if err := SeedRBACRedesign(db, tenantID, cfg, logger, true); err != nil {
		logger.Warnf("Failed to seed RBAC redesign: %v", err)
		// Don't fail completely if RBAC seed fails
	}

	// The default tenant never goes through the review pipeline, so give it an
	// onboarding record or the OnboardingGate would block it.
	if err := backfillActiveOnboarding(db, tenantID); err != nil {
		logger.Warnf("Failed to activate default tenant onboarding: %v", err)
	}

	// Seed Dashboard Cards
	if err := SeedDashboardCards(db, tenantID, logger); err != nil {
		logger.Warnf("Failed to seed dashboard cards: %v", err)
		// Don't fail completely if dashboard seeding fails
	}

	logger.Info("Seeding completed successfully")
	return nil
}

// seedDefaultTenant creates the DEFAULT_TENANT_ID tenant row when it is missing,
// with that exact id, so the roles, grants and admin seeded for it can be used.
func seedDefaultTenant(db *gorm.DB, tenantID uuid.UUID, logger *zap.SugaredLogger) error {
	var existingTenant models.Tenant
	if err := db.Unscoped().Where("id = ?", tenantID).First(&existingTenant).Error; err == nil {
		return nil
	} else if err != gorm.ErrRecordNotFound {
		return err
	}

	namePrefix := strings.ToUpper(strings.Split(tenantID.String(), "-")[0])
	err := db.Where("name = ?", namePrefix).First(&existingTenant).Error
	if err != nil {
		if gorm.ErrRecordNotFound == err {
			// Create default branding with semantic colors
			defaultBranding := models.TenantBranding{
				PrimaryColor:     "#1e5631", // Green
				SecondaryColor:   "#febb00", // Gold/Yellow
				AccentColor:      "#172E70", // Dark Blue
				DestructiveColor: "#dc2626", // Red
				SuccessColor:     "#10b981", // Emerald Green
				ShortName:        namePrefix,
				LongName:         namePrefix,
				Tagline:          "Professional Services",
			}

			defaultConfig := models.TenantConfig{
				Branding: defaultBranding,
				Settings: models.TenantSettings{
					AllowPublicRegistration: false,
					Enforce2FA:              false,
				},
			}

			configJSON, _ := json.Marshal(defaultConfig)

			tenant := models.Tenant{
				BaseModel: models.BaseModel{ID: tenantID},
				Name:      namePrefix,
				Status:    "active",
				Type:      "professional",
				Config:    string(configJSON),
				Features:  "{}",
			}
			if err := db.Create(&tenant).Error; err != nil {
				logger.Errorf("Failed to seed tenant: %v", err)
				return err
			}
			logger.Info("Seeded default tenant")
		} else {
			return err
		}
	} else {
		return fmt.Errorf("a tenant named %q already exists with another id; it cannot be used as DEFAULT_TENANT_ID %s", namePrefix, tenantID)
	}

	return nil
}

// seedIQ360Admin seeds the default IQ360Admin user in the unified database
func seedIQ360Admin(db *gorm.DB, cfg *config.Config, logger *zap.SugaredLogger) error {
	var count int64
	db.Model(&models.IQ360Admin{}).Count(&count)
	if count > 0 {
		logger.Info("IQ360Admin already seeded, skipping.")
		return nil
	}

	// Hash password
	hash, err := bcrypt.GenerateFromPassword([]byte(cfg.IQ360AdminPassword), 12)
	if err != nil {
		logger.Errorf("Failed to hash IQ360Admin password: %v", err)
		return err
	}

	sa := models.IQ360Admin{
		Email:        cfg.IQ360AdminEmail,
		PasswordHash: string(hash),
	}

	if err := db.Create(&sa).Error; err != nil {
		logger.Errorf("Failed to create IQ360Admin: %v", err)
		return err
	}

	logger.Info("Seeded default IQ360Admin")
	return nil
}

// SeedTenantDB seeds a tenant database (Exported)
func SeedTenantDB(db *gorm.DB, tenantID string, cfg *config.Config, logger *zap.SugaredLogger) error {
	// Seed basic organizational roles (Super Admin, etc.)
	// Note: Most of this is now primary in SeedRBACRedesign.
	// We keep this for backward compatibility and to ensure the role exists.

	// Define Roles (legacy - for backward compatibility with existing features)
	// These can coexist with the new RBAC system roles
	roles := []models.Role{
		{TenantID: tenantID, Name: "super_admin", Slug: "super_admin", IsSystem: true, Description: "System Administrator with full access"},
		{TenantID: tenantID, Name: "finance", Slug: "finance", IsSystem: false, Description: "Finance Team"},
		{TenantID: tenantID, Name: "hr_officer", Slug: "hr_officer", IsSystem: false, Description: "HR Officer — manages staff records and leave"},
		{TenantID: tenantID, Name: "dept_head", Slug: "dept_head", IsSystem: false, Description: "Department Head — approves departmental leave requests"},
	}

	roleMap := make(map[string]models.Role)
	for _, r := range roles {
		var role models.Role
		err := db.Where("slug = ? AND tenant_id = ?", r.Slug, tenantID).First(&role).Error
		if err != nil {
			if gorm.ErrRecordNotFound == err {
				if err := db.Create(&r).Error; err != nil {
					logger.Errorf("Failed to seed role %s: %v", r.Name, err)
					return err
				}
				role = r
			} else {
				return err
			}
		}
		roleMap[role.Name] = role
	}

	// Assign all current permissions to Super Admin role as a fallback/reinforcement
	var allPerms []models.Permission
	if err := db.Where("tenant_id = ?", tenantID).Find(&allPerms).Error; err != nil {
		return err
	}
	if superAdminRole, ok := roleMap["super_admin"]; ok {
		if err := replaceRolePermissions(db, superAdminRole, allPerms, tenantID); err != nil {
			return err
		}
	}

	// Assign HR permissions to the HR Officer role (filtering by code)
	var hrPerms []models.Permission
	if err := db.Where("tenant_id = ? AND (code LIKE 'hr.%' OR code IN ('view_documents', 'upload_documents'))", tenantID).Find(&hrPerms).Error; err != nil {
		return err
	}
	if hrOfficerRole, ok := roleMap["hr_officer"]; ok {
		if err := replaceRolePermissions(db, hrOfficerRole, hrPerms, tenantID); err != nil {
			return err
		}
	}

	// Assign dept head permissions (filtering by code)
	var deptHeadPerms []models.Permission
	if err := db.Where("tenant_id = ? AND (code IN ('hr.staff.view', 'hr.leave.view', 'hr.leave.manage', 'hr.leave.request', 'view_documents', 'upload_documents', 'approve_documents'))", tenantID).Find(&deptHeadPerms).Error; err != nil {
		return err
	}
	if deptHeadRole, ok := roleMap["dept_head"]; ok {
		if err := replaceRolePermissions(db, deptHeadRole, deptHeadPerms, tenantID); err != nil {
			return err
		}
	}

	// Default admin user creation is already handled by SeedRBACRedesign.
	// Update role_slug if the user already exists from a previous partial run.
	if err := db.Model(&models.User{}).Where("email = ? AND tenant_id = ?", cfg.SeedAdminEmail, tenantID).Updates(map[string]interface{}{
		"role_slug": "super_admin",
	}).Error; err != nil {
		return err
	}

	logger.Infof("Seeded tenant: %s", tenantID)
	return nil
}
