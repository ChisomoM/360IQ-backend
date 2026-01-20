package db

import (
	"backend/models"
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
		if err := SeedTenantDB(tenantDB, name, cfg, logger); err != nil {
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
	namePrefix := strings.ToUpper(strings.Split(cfg.DefaultTenantID, "-")[0])
	var tenant models.Tenant
	err := db.Where("name = ?", namePrefix).First(&tenant).Error
	if err != nil {
		if gorm.ErrRecordNotFound == err {
			tenant = models.Tenant{
				Name:     namePrefix,
				DBName:   cfg.DefaultTenantID,
				Status:   "active",
				Config:   "{}",
				Features: "{}",
			}
			if err := db.Create(&tenant).Error; err != nil {
				logger.Errorf("Failed to seed tenant: %v", err)
				return err
			}
		} else {
			return err
		}
	}
	logger.Info("Seeded meta DB")
	return nil
}

// SeedTenantDB seeds a tenant database (Exported)
func SeedTenantDB(db *gorm.DB, name string, cfg *config.Config, logger *zap.SugaredLogger) error {
	// Define all permissions with categories
	permissions := []models.Permission{
		// Member Management
		{Code: "view_all_members", Category: "MEMBERS", IsGlobalOnly: true, Description: "Can view all member records across the union"},
		{Code: "view_region_members", Category: "MEMBERS", Description: "Can view members in assigned regions"},
		{Code: "approve_members_batch", Category: "MEMBERS", IsGlobalOnly: true, Description: "Can approve bulk member applications"},
		{Code: "approve_members_single", Category: "MEMBERS", Description: "Can approve individual member applications"},
		{Code: "delete_member", Category: "MEMBERS", IsGlobalOnly: true, Description: "Can delete member records"},
		{Code: "edit_member", Category: "MEMBERS", Description: "Can edit member details"},

		// Join Applications
		{Code: "view_applications", Category: "MEMBERS", Description: "Can view membership applications"},
		{Code: "manage_applications", Category: "MEMBERS", Description: "Can approve or reject applications"},

		// Partnerships
		{Code: "view_partnerships", Category: "PARTNERSHIPS", Description: "Can view all partnerships"},
		{Code: "manage_partnerships", Category: "PARTNERSHIPS", IsGlobalOnly: true, Description: "Can create/edit/delete partnerships"},

		// Financial
		{Code: "view_all_financials", Category: "FINANCE", IsGlobalOnly: true, Description: "Can view all union financial reports"},
		{Code: "view_region_financials", Category: "FINANCE", Description: "Can view financial data for assigned regions"},
		{Code: "process_payment_small", Category: "FINANCE", Description: "Can process payments under K3000"},
		{Code: "process_payment_large", Category: "FINANCE", IsGlobalOnly: true, Description: "Can process payments over K3000"},
		{Code: "approve_payouts", Category: "FINANCE", IsGlobalOnly: true, Description: "Can approve affiliate and reward payouts"},

		// System & Support
		{Code: "manage_users", Category: "SYSTEM", IsGlobalOnly: true, Description: "Can manage internal administrative users"},
		{Code: "view_audit_logs", Category: "SYSTEM", IsGlobalOnly: true, Description: "Can view system-wide audit logs"},
		{Code: "system_settings", Category: "SYSTEM", IsGlobalOnly: true, Description: "Can modify global system configuration"},
		{Code: "view_approvals", Category: "SYSTEM", Description: "Can view the approval request queue"},
		{Code: "send_sms_all", Category: "SYSTEM", IsGlobalOnly: true, Description: "Can send SMS to all members"},
		{Code: "send_sms_region", Category: "SYSTEM", Description: "Can send SMS to region members"},
	}

	// Seed all permissions
	var seededPermissions []models.Permission
	for _, p := range permissions {
		var perm models.Permission
		// Find existing or create/update
		if err := db.Where("code = ?", p.Code).First(&perm).Error; err != nil {
			if gorm.ErrRecordNotFound == err {
				if err := db.Create(&p).Error; err != nil {
					logger.Errorf("Failed to seed permission %s: %v", p.Code, err)
					return err
				}
				perm = p
			} else {
				return err
			}
		} else {
			// Update existing permission fields
			db.Model(&perm).Updates(map[string]interface{}{
				"category":       p.Category,
				"is_global_only": p.IsGlobalOnly,
				"description":    p.Description,
			})
		}
		seededPermissions = append(seededPermissions, perm)
	}

	// Define Roles with Levels
	roles := []models.Role{
		{Name: "super_admin", Level: "global", Description: "System Administrator with full access"},
		{Name: "president", Level: "global", Description: "Union President"},
		{Name: "vice_president", Level: "global", Description: "Union Vice President"},
		{Name: "regional_admin", Level: "provincial", Description: "Provincial Administrator"},
		{Name: "district_admin", Level: "district", Description: "District Administrator"}, // New role
		{Name: "operations", Level: "global", Description: "Operations Team"},
		{Name: "finance", Level: "global", Description: "Finance Team"},
		{Name: "support", Level: "global", Description: "Support Team"},
		{Name: "teacher", Level: "district", IsDefault: true, Description: "Standard Member"},
	}

	roleMap := make(map[string]models.Role)
	for _, r := range roles {
		var role models.Role
		err := db.Where("name = ?", r.Name).First(&role).Error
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

	// Update Super Admin Permissions
	superAdminRole := roleMap["super_admin"]
	db.Model(&superAdminRole).Association("Permissions").Replace(seededPermissions)

	// Create default admin user
	var user models.User
	err := db.Where("email = ?", "admin@zute.zm").First(&user).Error
	if err != nil {
		if gorm.ErrRecordNotFound == err {
			user = models.User{
				Email:           "admin@zute.zm",
				PasswordHash:    "$2a$12$RGSxmjwMm0HfK1asIHHxYO0uPQHw60h7R8.cTg/eSjhZ/r.oFuk86", // "password"
				RoleID:          superAdminRole.ID,
				IsActive:        true,
				IsVerified:      true,
				FirstName:       "System",
				LastName:        "Admin",
				AssignedRegions: "[]",
			}
			if err := db.Create(&user).Error; err != nil {
				logger.Errorf("Failed to seed user: %v", err)
				return err
			}
		} else {
			return err
		}
	}

	// Ensure existing admin user has the correct role and is active/verified
	db.Model(&user).Updates(map[string]interface{}{
		"role_id":       superAdminRole.ID,
		"is_active":     true,
		"is_verified":   true,
		"password_hash": "$2a$12$RGSxmjwMm0HfK1asIHHxYO0uPQHw60h7R8.cTg/eSjhZ/r.oFuk86", // "password"
	})
	logger.Infof("Seeded tenant DB: %s", name)
	return nil
}
