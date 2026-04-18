package db

import (
	"backend/models"
	config "backend/pkg"

	"go.uber.org/zap"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

// SeedRBACRedesign seeds the new RBAC system (3 system roles + 28 permissions)
// This is idempotent and safe to call multiple times
func SeedRBACRedesign(db *gorm.DB, tenantID string, cfg *config.Config, logger *zap.SugaredLogger) error {
	logger.Info("Seeding RBAC redesign...")

	// Define 28 granular permissions in Resource.Action format
	permissions := []models.Permission{
		// Roles Management
		{TenantID: tenantID, Code: "roles.read", Description: "List roles and their permissions"},
		{TenantID: tenantID, Code: "roles.update", Description: "Update role permissions"},
		{TenantID: tenantID, Code: "roles.manage", Description: "Full management of roles and permissions"},

		// Permissions Management
		{TenantID: tenantID, Code: "permissions.read", Description: "List all permissions"},
		{TenantID: tenantID, Code: "permissions.create", Description: "Create new permissions"},

		// Users Management
		{TenantID: tenantID, Code: "users.read", Description: "View user details and list users"},
		{TenantID: tenantID, Code: "users.create", Description: "Create new users"},
		{TenantID: tenantID, Code: "users.update", Description: "Update user details and permissions"},
		{TenantID: tenantID, Code: "users.delete", Description: "Delete users"},
		{TenantID: tenantID, Code: "users.write", Description: "General write access for users"},

		// Documents Management
		{TenantID: tenantID, Code: "documents.read", Description: "View and download documents"},
		{TenantID: tenantID, Code: "documents.create", Description: "Upload new documents"},
		{TenantID: tenantID, Code: "documents.update", Description: "Edit document metadata"},
		{TenantID: tenantID, Code: "documents.delete", Description: "Delete documents"},
		{TenantID: tenantID, Code: "documents.approve", Description: "Approve document workflows"},
		{TenantID: tenantID, Code: "documents.sign", Description: "Electronically sign documents"},
		{TenantID: tenantID, Code: "documents.export", Description: "Export documents in bulk"},
		{TenantID: tenantID, Code: "documents.write", Description: "General write access for documents"},
		{TenantID: tenantID, Code: "documents.view_all", Description: "View all documents regardless of department or ownership"},

		// Departments Management
		{TenantID: tenantID, Code: "departments.read", Description: "View departments"},
		{TenantID: tenantID, Code: "departments.create", Description: "Create departments"},
		{TenantID: tenantID, Code: "departments.update", Description: "Update departments"},
		{TenantID: tenantID, Code: "departments.delete", Description: "Delete departments"},
		{TenantID: tenantID, Code: "departments.manage", Description: "Full management of departments"},
		{TenantID: tenantID, Code: "departments.view_all", Description: "View all departments regardless of assignment scope"},

		// Workflows Management
		{TenantID: tenantID, Code: "workflows.read", Description: "View document workflows"},
		{TenantID: tenantID, Code: "workflows.create", Description: "Create new document workflows"},
		{TenantID: tenantID, Code: "workflows.approve", Description: "Approve workflow steps"},

		// Approvals Management
		{TenantID: tenantID, Code: "approvals.read", Description: "View approval requests"},
		{TenantID: tenantID, Code: "approvals.approve", Description: "Approve or reject requests"},

		// Audit Logs
		{TenantID: tenantID, Code: "audit.read", Description: "View system audit logs"},
		{TenantID: tenantID, Code: "audit.write", Description: "Write entries to the audit log"},

		// Analytics
		{TenantID: tenantID, Code: "analytics.read", Description: "View analytics dashboards"},
		{TenantID: tenantID, Code: "analytics.export", Description: "Export analytics data"},

		// Dashboard
		{TenantID: tenantID, Code: "view_analytics", Description: "View analytics and dashboard cards"},
		{TenantID: tenantID, Code: "view_escalations", Description: "View escalations and overdue items"},
		{TenantID: tenantID, Code: "configure_dashboard_cards", Description: "Configure dashboard card visibility and layout"},

		// Maker-Checker Workflow
		{TenantID: tenantID, Code: "maker_checker.read", Description: "View maker-checker requests"},
		{TenantID: tenantID, Code: "maker_checker.request", Description: "Create maker-checker requests"},
		{TenantID: tenantID, Code: "maker_checker.approve", Description: "Approve maker-checker requests"},
		{TenantID: tenantID, Code: "maker_checker.reject", Description: "Reject maker-checker requests"},
		{TenantID: tenantID, Code: "maker_checker.manage", Description: "Manage maker-checker rules"},

		// Financial Management (Complete)
		{TenantID: tenantID, Code: "finance.read", Description: "View financial records and reports"},
		{TenantID: tenantID, Code: "finance.create", Description: "Create new financial records"},
		{TenantID: tenantID, Code: "finance.update", Description: "Update existing financial records"},
		{TenantID: tenantID, Code: "finance.delete", Description: "Delete financial records"},
		{TenantID: tenantID, Code: "finance.reports.view", Description: "View financial performance analytics"},

		// HR Management (Complete)
		{TenantID: tenantID, Code: "hr.staff.view", Description: "View staff HR profiles"},
		{TenantID: tenantID, Code: "hr.staff.manage", Description: "Create and update staff HR profiles"},
		{TenantID: tenantID, Code: "hr.leave.view", Description: "View all leave requests"},
		{TenantID: tenantID, Code: "hr.leave.manage", Description: "Approve or reject leave requests"},
		{TenantID: tenantID, Code: "hr.leave.request", Description: "Submit personal leave requests"},
		{TenantID: tenantID, Code: "hr.applications.view", Description: "View staff onboarding applications"},
		{TenantID: tenantID, Code: "hr.applications.manage", Description: "Approve or reject staff onboarding applications"},
		{TenantID: tenantID, Code: "hr.analytics.view", Description: "View HR analytics dashboards"},
		{TenantID: tenantID, Code: "hr.staff.read", Description: "Read access for staff profiles"},
		{TenantID: tenantID, Code: "hr.staff.write", Description: "Write access for staff profiles"},
		{TenantID: tenantID, Code: "hr.leave.read", Description: "Read access for leave requests"},
		{TenantID: tenantID, Code: "hr.leave.write", Description: "Write access for leave requests"},
		{TenantID: tenantID, Code: "hr.leave.approve", Description: "Approval access for leave requests"},
		{TenantID: tenantID, Code: "hr.reports.export", Description: "Export access for HR reports"},

		// System Settings
		{TenantID: tenantID, Code: "system.settings.update", Description: "Modify global system configuration"},
		{TenantID: tenantID, Code: "system.settings", Description: "General system settings access"},
	}

	// Seed all permissions (idempotent)
	var seededPermissions []models.Permission
	for _, p := range permissions {
		var perm models.Permission
		err := db.Where("code = ? AND tenant_id = ?", p.Code, tenantID).First(&perm).Error
		if err != nil {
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
			// Update description if changed
			db.Model(&perm).Update("description", p.Description)
		}
		seededPermissions = append(seededPermissions, perm)
	}

	logger.Infof("Seeded %d RBAC permissions", len(seededPermissions))

	// Define 3 system roles with slugs
	roles := []models.Role{
		{
			TenantID:    tenantID,
			Name:        "Super Administrator",
			Slug:        "super_admin",
			Description: "Full system access with all permissions",
			IsSystem:    true,
			IsDefault:   false,
		},
		{
			TenantID:    tenantID,
			Name:        "Administrator",
			Slug:        "admin",
			Description: "Administrative access for managing users and departments",
			IsSystem:    true,
			IsDefault:   false,
		},
		{
			TenantID:    tenantID,
			Name:        "User",
			Slug:        "user",
			Description: "Standard user with basic permissions",
			IsSystem:    true,
			IsDefault:   true,
		},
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
		} else {
			// Update role details
			db.Model(&role).Updates(map[string]interface{}{
				"name":        r.Name,
				"description": r.Description,
				"is_system":   true,
			})
		}
		roleMap[role.Slug] = role
	}

	logger.Infof("Seeded %d system roles", len(roleMap))

	// Assign permissions to roles
	// Super Admin gets ALL permissions
	superAdmin := roleMap["super_admin"]
	db.Model(&superAdmin).Association("Permissions").Replace(seededPermissions)

	// Admin gets most permissions except system-critical ones
	var adminPerms []models.Permission
	excludedAdminCodes := map[string]bool{
		"roles.update":         true, // Cannot modify role permissions
		"maker_checker.manage": true, // Cannot manage MC rules
	}
	for _, p := range seededPermissions {
		if !excludedAdminCodes[p.Code] {
			adminPerms = append(adminPerms, p)
		}
	}
	admin := roleMap["admin"]
	db.Model(&admin).Association("Permissions").Replace(adminPerms)

	// User gets basic read permissions
	var userPerms []models.Permission
	basicUserCodes := map[string]bool{
		"documents.read":        true,
		"documents.create":      true,
		"departments.read":      true,
		"approvals.read":        true,
		"maker_checker.read":    true,
		"maker_checker.request": true,
		"workflows.read":        true,
		"workflows.create":      true,
	}
	for _, p := range seededPermissions {
		if basicUserCodes[p.Code] {
			userPerms = append(userPerms, p)
		}
	}
	user := roleMap["user"]
	db.Model(&user).Association("Permissions").Replace(userPerms)

	logger.Info("Assigned permissions to system roles")

	// Create or update default super admin user
	var superAdminUser models.User
	err := db.Where("email = ? AND tenant_id = ?", "admin@unidims.com", tenantID).First(&superAdminUser).Error
	if err != nil {
		if gorm.ErrRecordNotFound == err {
			// Create new super admin
			hash, _ := bcrypt.GenerateFromPassword([]byte("password"), 12)
			superAdminUser = models.User{
				TenantID:     tenantID,
				Email:        "admin@unidims.com",
				PasswordHash: string(hash),
				RoleSlug:     "super_admin",
				IsActive:     true,
				IsVerified:   true,
				FirstName:    "System",
				LastName:     "Administrator",
			}
			if err := db.Create(&superAdminUser).Error; err != nil {
				logger.Errorf("Failed to seed super admin user: %v", err)
				return err
			}
			logger.Info("Created default super admin user: admin@unidims.com / password")
		} else {
			return err
		}
	} else {
		// Update existing user to super_admin role
		db.Model(&superAdminUser).Update("role_slug", "super_admin")
		logger.Info("Updated existing admin user to super_admin role")
	}

	logger.Info("RBAC redesign seeding completed successfully")
	return nil
}
