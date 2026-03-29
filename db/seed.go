package db

import (
	"backend/models"
	config "backend/pkg"

	// "fmt"
	"os"
	"strings"

	// "time"

	// "github.com/google/uuid"
	"go.uber.org/zap"
	"golang.org/x/crypto/bcrypt"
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
	} else {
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
					Type:     "professional",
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
		logger.Info("Seeded meta DB with default tenant")
	}

	// Seed default AvecAdmin
	if err := seedAvecAdmin(db, logger); err != nil {
		logger.Errorf("Failed to seed AvecAdmin: %v", err)
		return err
	}

	return nil
}

// seedAvecAdmin seeds the default AvecAdmin user in meta DB
func seedAvecAdmin(db *gorm.DB, logger *zap.SugaredLogger) error {
	var count int64
	db.Model(&models.AvecAdmin{}).Count(&count)
	if count > 0 {
		logger.Info("AvecAdmin already seeded, skipping.")
		return nil
	}

	// Get password from env or use default
	password := os.Getenv("SUPER_ADMIN_PASSWORD")
	if password == "" {
		password = "ControlHub@123"
	}

	// Hash password
	hash, err := bcrypt.GenerateFromPassword([]byte(password), 12)
	if err != nil {
		logger.Errorf("Failed to hash AvecAdmin password: %v", err)
		return err
	}

	sa := models.AvecAdmin{
		Email:        "controlhub@avec.local",
		PasswordHash: string(hash),
	}

	if err := db.Create(&sa).Error; err != nil {
		logger.Errorf("Failed to create AvecAdmin: %v", err)
		return err
	}

	logger.Info("Seeded default AvecAdmin")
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

		// UNIDIS DMS Permissions
		{Code: "manage_departments", Category: "DMS", IsGlobalOnly: true, Description: "Can create/edit/delete departments"},
		{Code: "view_departments", Category: "DMS", Description: "Can view department details"},
		{Code: "upload_documents", Category: "DMS", Description: "Can upload new documents"},
		{Code: "view_documents", Category: "DMS", Description: "Can view and download documents"},
		{Code: "manage_documents", Category: "DMS", Description: "Can manage document versions and metadata"},
		{Code: "approve_documents", Category: "DMS", IsGlobalOnly: true, Description: "Can approve or reject document workflows"},
		{Code: "sign_documents", Category: "DMS", Description: "Can electronically sign documents"},
		{Code: "request_signature", Category: "DMS", Description: "Can request others to sign documents"},

		// Payment Management (Extended)
		{Code: "view_payments", Category: "FINANCE", Description: "Can view payment records"},
		{Code: "manage_payments", Category: "FINANCE", Description: "Can verify/reject payments"},

		// Analytics Permissions
		{Code: "view_program_analytics", Category: "ANALYTICS", Description: "View program performance metrics"},
		{Code: "export_analytics_data", Category: "ANALYTICS", Description: "Export analytics data to CSV"},

		// HR Module Permissions
		{Code: "hr.staff.view", Category: "HR", Description: "Can view staff HR profiles"},
		{Code: "hr.staff.manage", Category: "HR", Description: "Can create and update staff HR profiles"},
		{Code: "hr.leave.view", Category: "HR", Description: "Can view all leave requests"},
		{Code: "hr.leave.manage", Category: "HR", Description: "Can approve or reject leave requests"},
		{Code: "hr.leave.request", Category: "HR", Description: "Can submit own leave requests"},
		{Code: "hr.analytics.view", Category: "HR", Description: "Can view HR analytics dashboard"},
		{Code: "hr.reports.export", Category: "HR", Description: "Can export HR reports"},
		{Code: "hr.applications.view", Category: "HR", Description: "Can view staff onboarding applications"},
		{Code: "hr.applications.manage", Category: "HR", Description: "Can approve or reject staff onboarding applications"},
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
		{Name: "hr_officer", Level: "global", Description: "HR Officer — manages staff records and leave"},
		{Name: "dept_head", Level: "global", Description: "Department Head — approves departmental leave requests"},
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
	AvecAdminRole := roleMap["super_admin"]
	db.Model(&AvecAdminRole).Association("Permissions").Replace(seededPermissions)

	// Assign HR permissions to the HR Officer role
	var hrPerms []models.Permission
	for _, p := range seededPermissions {
		switch p.Code {
		case "hr.staff.view", "hr.staff.manage",
			"hr.leave.view", "hr.leave.manage", "hr.leave.request",
			"hr.analytics.view", "hr.reports.export",
			"hr.applications.view", "hr.applications.manage",
			"view_documents", "upload_documents":
			hrPerms = append(hrPerms, p)
		}
	}
	if hrOfficerRole, ok := roleMap["hr_officer"]; ok {
		db.Model(&hrOfficerRole).Association("Permissions").Replace(hrPerms)
	}

	// Assign dept head permissions
	var deptHeadPerms []models.Permission
	for _, p := range seededPermissions {
		switch p.Code {
		case "hr.staff.view", "hr.leave.view", "hr.leave.manage", "hr.leave.request",
			"view_documents", "upload_documents", "approve_documents":
			deptHeadPerms = append(deptHeadPerms, p)
		}
	}
	if deptHeadRole, ok := roleMap["dept_head"]; ok {
		db.Model(&deptHeadRole).Association("Permissions").Replace(deptHeadPerms)
	}

	// Create default admin user
	var user models.User
	err := db.Where("email = ?", "admin@unidims.com").First(&user).Error
	if err != nil {
		if gorm.ErrRecordNotFound == err {
			user = models.User{
				Email:        "admin@unidims.com",
				PasswordHash: "$2a$12$RGSxmjwMm0HfK1asIHHxYO0uPQHw60h7R8.cTg/eSjhZ/r.oFuk86", // "password"
				RoleID:       AvecAdminRole.ID,
				IsActive:     true,
				IsVerified:   true,
				FirstName:    "System",
				LastName:     "Admin",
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
		"role_id":       AvecAdminRole.ID,
		"is_active":     true,
		"is_verified":   true,
		"password_hash": "$2a$12$RGSxmjwMm0HfK1asIHHxYO0uPQHw60h7R8.cTg/eSjhZ/r.oFuk86", // "password"
	})

	logger.Infof("Seeded tenant DB: %s", name)
	return nil
}
