package db

import (
	"backend/models"
	config "backend/pkg"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

// rolePermEntry is a lightweight struct used for raw role_permissions inserts.
// GORM's Association.Replace() does not set tenant_id on join-table rows, which
// violates the NOT NULL constraint on role_permissions.tenant_id.
type rolePermEntry struct {
	RoleID       uuid.UUID `gorm:"column:role_id"`
	PermissionID uuid.UUID `gorm:"column:permission_id"`
	TenantID     string    `gorm:"column:tenant_id"`
}

// replaceRolePermissions deletes all existing role_permissions rows for a given
// role and re-inserts them with tenant_id correctly set. It replaces the GORM
// Association API which cannot populate the extra tenant_id column.
func replaceRolePermissions(db *gorm.DB, role models.Role, perms []models.Permission, tenantID string) error {
	// The system grants are written once per role. Seeding runs again at approval and on every
	// development start, and must not wipe the ProfileIQ and CaptureIQ grants, grants an admin
	// added, or ones an admin revoked.
	marker := "rbac_seed:" + role.ID.String()
	if done, err := hasMarker(db, marker); err != nil {
		return err
	} else if done {
		return nil
	}
	if err := replaceRolePermissionsNow(db, role, perms, tenantID); err != nil {
		return err
	}
	return setMarker(db, marker)
}

func replaceRolePermissionsNow(db *gorm.DB, role models.Role, perms []models.Permission, tenantID string) error {
	if err := db.Exec("DELETE FROM role_permissions WHERE role_id = ?", role.ID).Error; err != nil {
		return err
	}
	if len(perms) == 0 {
		return nil
	}
	rows := make([]rolePermEntry, 0, len(perms))
	for _, p := range perms {
		rows = append(rows, rolePermEntry{
			RoleID:       role.ID,
			PermissionID: p.ID,
			TenantID:     tenantID,
		})
	}
	return db.Table("role_permissions").CreateInBatches(rows, 50).Error
}

// SeedRBACRedesign seeds the new RBAC system (3 system roles + 28 permissions)
// This is idempotent and safe to call multiple times.
// createDefaultAdmin controls whether the configured SEED_ADMIN_EMAIL default
// account is created — only the default tenant should ever get it.
func SeedRBACRedesign(db *gorm.DB, tenantID string, cfg *config.Config, logger *zap.SugaredLogger, createDefaultAdmin bool) error {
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

		// ResearchIQ: possible politically exposed persons are sensitive, so only
		// administrators see and decide them by default.
		{TenantID: tenantID, Code: "research.pep", Description: "View and decide possible politically exposed person matches"},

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
			if err := db.Model(&perm).Update("description", p.Description).Error; err != nil {
				return err
			}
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
			if err := db.Model(&role).Updates(map[string]interface{}{
				"name":        r.Name,
				"description": r.Description,
				"is_system":   true,
			}).Error; err != nil {
				return err
			}
		}
		roleMap[role.Slug] = role
	}

	logger.Infof("Seeded %d system roles", len(roleMap))

	// Assign permissions to roles
	// Super Admin gets ALL permissions
	superAdmin := roleMap["super_admin"]
	if err := replaceRolePermissions(db, superAdmin, seededPermissions, tenantID); err != nil {
		return err
	}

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
	if err := replaceRolePermissions(db, admin, adminPerms, tenantID); err != nil {
		return err
	}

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
		"workflows.approve":     true,
	}
	for _, p := range seededPermissions {
		if basicUserCodes[p.Code] {
			userPerms = append(userPerms, p)
		}
	}
	user := roleMap["user"]
	if err := replaceRolePermissions(db, user, userPerms, tenantID); err != nil {
		return err
	}

	logger.Info("Assigned permissions to system roles")

	// ProfileIQ permissions are added after the role assignment above, which
	// replaces role grants wholesale.
	if err := EnsureProfilePermissions(db, tenantID); err != nil {
		return err
	}
	if err := EnsureCapturePermissions(db, tenantID); err != nil {
		return err
	}
	if err := EnsureContractPermissions(db, tenantID); err != nil {
		return err
	}
	if err := EnsureDealPermissions(db, tenantID); err != nil {
		return err
	}

	if createDefaultAdmin {
		// Create or update default super admin user
		var superAdminUser models.User
		err := db.Where("email = ? AND tenant_id = ?", cfg.SeedAdminEmail, tenantID).First(&superAdminUser).Error
		if err != nil {
			if gorm.ErrRecordNotFound == err {
				// Create new super admin
				hash, _ := bcrypt.GenerateFromPassword([]byte(cfg.SeedAdminPassword), 12)
				superAdminUser = models.User{
					TenantID:     tenantID,
					Email:        cfg.SeedAdminEmail,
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
				logger.Infof("Created default super admin user: %s", cfg.SeedAdminEmail)
			} else {
				return err
			}
		} else {
			if err := db.Model(&superAdminUser).Update("role_slug", "super_admin").Error; err != nil {
				return err
			}
			logger.Info("Updated existing admin user to super_admin role")
		}
	}

	logger.Info("RBAC redesign seeding completed successfully")
	return nil
}
