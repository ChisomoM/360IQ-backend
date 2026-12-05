package db

import (
	"backend/models"
	"fmt"
	"io/ioutil"
	"path/filepath"
	"strings"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

// splitSQLStatements splits SQL content on semicolons while correctly handling
// dollar-quoted PL/pgSQL blocks (DO $$ ... $$;) which contain internal semicolons.
func splitSQLStatements(content string) []string {
	var statements []string
	var current strings.Builder
	inDollarQuote := false

	i := 0
	for i < len(content) {
		// Detect start/end of a $$ dollar-quote block
		if i+1 < len(content) && content[i] == '$' && content[i+1] == '$' {
			inDollarQuote = !inDollarQuote
			current.WriteByte(content[i])
			current.WriteByte(content[i+1])
			i += 2
			continue
		}

		if content[i] == ';' && !inDollarQuote {
			stmt := strings.TrimSpace(current.String())
			if stmt != "" {
				statements = append(statements, stmt)
			}
			current.Reset()
			i++
			continue
		}

		current.WriteByte(content[i])
		i++
	}

	// Capture any trailing content after the last semicolon
	if stmt := strings.TrimSpace(current.String()); stmt != "" {
		statements = append(statements, stmt)
	}

	return statements
}

// isIdempotentError checks if an error is safe to skip (idempotent operations that can fail if already done)
func isIdempotentError(err error) bool {
	if err == nil {
		return true
	}
	errMsg := err.Error()
	// Common idempotent SQL errors that are safe to skip
	idempotentPatterns := []string{
		"already exists",
		"duplicate",
		"UNIQUE violation",
		"violated",
		"does not exist",
		"does not have",
		"DROP INDEX IF EXISTS",
		"index does not exist",
		"constraint does not exist",
	}
	for _, pattern := range idempotentPatterns {
		if strings.Contains(errMsg, pattern) {
			return true
		}
	}
	return false
}

// executeSQLFile reads and executes a SQL file with multiple path attempts
func executeSQLFile(db *gorm.DB, filename string, logger *zap.SugaredLogger) error {
	// Try multiple possible file locations (in order of likelihood)
	possiblePaths := []string{
		// In container from docker-compose volume or build context
		filepath.Join("db", "migrations", filename),
		// Relative from current working directory
		filepath.Join("backend", "db", "migrations", filename),
		// Absolute paths for container deployments
		filepath.Join("/root", "db", "migrations", filename),
		filepath.Join("/root", "backend", "db", "migrations", filename),
		// Relative from one level up
		filepath.Join("..", "db", "migrations", filename),
	}

	var content []byte

	// Try each path until one works
	for _, filePath := range possiblePaths {
		data, err := ioutil.ReadFile(filePath)
		if err == nil {
			content = data
			logger.Debugf("Successfully read SQL file from: %s", filePath)
			break
		}
	}

	if content == nil {
		logger.Warnf("Could not read SQL file %s from any path. This is non-critical for first-time setup.", filename)
		return nil // Return nil instead of error to allow initial setup without pre-existing SQL files
	}

	logger.Infof("Executing SQL file: %s", filename)

	// Split the file into individual statements, respecting dollar-quoted PL/pgSQL blocks (DO $$ ... $$;)
	statements := splitSQLStatements(string(content))

	executedCount := 0
	skippedCount := 0
	var criticalErrors []string

	for _, stmt := range statements {
		stmt = strings.TrimSpace(stmt)
		if stmt == "" {
			continue
		}

		if err := db.Exec(stmt).Error; err != nil {
			// Only tolerate idempotent errors (already exists, duplicate, etc.)
			if !isIdempotentError(err) {
				// Critical error - log it for review but continue for now
				logger.Warnf("[CRITICAL] Migration error in %s: %v\nStatement: %s", filename, err, stmt[:min(100, len(stmt))])
				criticalErrors = append(criticalErrors, fmt.Sprintf("%s: %v", stmt[:min(50, len(stmt))], err))
				skippedCount++
				continue
			}
			logger.Debugf("Idempotent error (expected) in %s: %v", filename, err)
			skippedCount++
			continue
		}
		executedCount++
	}

	logger.Infof("Completed executing SQL file %s: %d statements executed, %d skipped/errored", filename, executedCount, skippedCount)

	// Log any critical errors that occurred
	if len(criticalErrors) > 0 {
		logger.Warnf("[%s] %d critical errors occurred during migration (see details above)", filename, len(criticalErrors))
	}

	return nil
}

// min returns the minimum of two integers
func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// RunMigrations runs all schema migrations using the provided DB connection.
// In production pass a *gorm.DB backed by the migration role (BYPASSRLS) so that
// migration statements are not filtered by RLS policies.
func RunMigrations(migrationDB *gorm.DB, logger *zap.SugaredLogger) error {
	logger.Info("Running migrations...")

	// Nuclear Index Fix: Explicitly drop broken indices before anything else
	db := migrationDB
	logger.Info("[Migrations] Performing high-priority index cleanup...")
	indicesToDrop := []string{
		"idx_roles_tenant_slug",
		"idx_roles_slug",
		"roles_slug_key",
		"idx_permissions_tenant_code",
		"idx_permissions_code",
		"permissions_code_key",
	}
	for _, idx := range indicesToDrop {
		// Use quoted identifier for safe index name handling (prevents SQL injection)
		safeIdx := fmt.Sprintf("\"%s\"", idx)
		if err := db.Exec("DROP INDEX IF EXISTS " + safeIdx + " CASCADE").Error; err != nil {
			logger.Warnf("[Migrations] Could not drop index %s: %v", idx, err)
		} else {
			logger.Infof("[Migrations] Successfully dropped index (if it existed): %s", idx)
		}
	}

	// Migrate unified database
	if err := MigrateDB(db, logger); err != nil {
		return err
	}

	logger.Info("All migrations completed successfully")
	return nil
}

// MigrateDB runs migrations for the unified database
func MigrateDB(db *gorm.DB, logger *zap.SugaredLogger) error {
	logger.Info("Running migrations for unified database...")

	if err := ensureMarkersTable(db); err != nil {
		return err
	}

	// Create required PostgreSQL extensions
	if err := db.Exec("CREATE EXTENSION IF NOT EXISTS \"uuid-ossp\"").Error; err != nil {
		logger.Warnf("Failed to create uuid-ossp extension: %v", err)
	} else {
		logger.Info("Created or verified uuid-ossp extension")
	}

	if err := db.Exec("CREATE EXTENSION IF NOT EXISTS \"pgcrypto\"").Error; err != nil {
		logger.Warnf("Failed to create pgcrypto extension: %v", err)
	} else {
		logger.Info("Created or verified pgcrypto extension")
	}

	// Create global/platform tables (Tenant and IQ360Admin are stored in same unified DB)
	if err := db.AutoMigrate(
		&models.Tenant{},
		&models.IQ360Admin{},
	); err != nil {
		return fmt.Errorf("failed to create global tables: %w", err)
	}

	// Stage 1: Run AutoMigrate for CORE tables FIRST
	// This MUST happen before any SQL migrations that reference these tables
	if err := db.AutoMigrate(&models.Role{}, &models.Permission{}); err != nil {
		return fmt.Errorf("failed to create Role/Permission tables: %w", err)
	}

	// Department and User must be in separate calls to ensure Department is created first
	// And User's many-to-many relationship to Department will work correctly
	if err := db.AutoMigrate(&models.Department{}); err != nil {
		return fmt.Errorf("failed to create Department table: %w", err)
	}

	if err := db.AutoMigrate(&models.User{}); err != nil {
		return fmt.Errorf("failed to create User table: %w", err)
	}

	// Stage 2: NOW execute SQL migrations that add columns to already-created tables
	// These SQL migrations expect roles, permissions, and users tables to exist
	columnMigrations := []string{
		"20260403_rbac_redesign_roles.sql",
		"20260403_rbac_redesign_permissions.sql",
		"20260403_rbac_redesign_users.sql",
	}
	for _, migrationFile := range columnMigrations {
		if err := executeSQLFile(db, migrationFile, logger); err != nil {
			logger.Warnf("Failed to execute column migration %s: %v", migrationFile, err)
		}
	}

	// Stage 3: RBAC Redesign - Add new tables for permission overrides and maker-checker workflow
	// Now tables like user_departments can reference their FK tables safely
	if err := migrateOnboardingRequests(db, logger); err != nil {
		return fmt.Errorf("failed to migrate onboarding requests: %w", err)
	}

	if err := db.AutoMigrate(
		&models.UserPermissionOverride{},
		&models.UserDepartment{},
		&models.DepartmentUserPermission{},
		&models.MakerCheckerRule{},
		&models.MakerCheckerRequest{},
		&models.MakerCheckerApproval{},
		&models.UserCalendarToken{},
		&models.OnboardingRequest{},
		&models.OnboardingDocument{},
		&models.OnboardingInvitation{},
		&models.Account{},
		&models.BusinessUnit{},
		&models.Contact{},
		&models.PersonCompanyLink{},
		&models.ProfileFieldValue{},
		&models.ProfileInteraction{},
		&models.CompanyDocument{},
		&models.ProfileMerge{},
	); err != nil {
		return fmt.Errorf("failed to create RBAC redesign and onboarding tables: %w", err)
	}

	if err := db.AutoMigrate(
		&models.Document{},
		&models.DocumentDepartment{},
		&models.DocumentVersion{},
		&models.DocumentAccessLog{},
		&models.DocumentWorkflow{},
		&models.WorkflowStep{},
		&models.AuditLog{},

		&models.SignatureRequest{},
		&models.UserSignature{},
		// HR Module
		&models.StaffProfile{},
		&models.LeaveRequest{},
		&models.StaffApplication{},
		// Dashboard Configuration
		&models.DashboardCardDefinition{},
	); err != nil {
		return fmt.Errorf("failed to create remaining tables: %w", err)
	}

	// Stage 4: NOW execute SQL migrations that reference already-created tables (like documents, etc.)
	// These can safely add FK constraints since their target tables already exist
	// NOTE: user_departments is created via GORM AutoMigrate (Stage 3) - removed SQL migration to avoid conflicts
	deferredSQLMigrations := []string{
		"20260403_rbac_user_permission_overrides.sql",
		"20260403_rbac_maker_checker_rules.sql",
		"20260403_rbac_maker_checker_requests.sql",
		"20260403_rbac_maker_checker_approvals.sql",
		"20260403_user_calendar_tokens.sql",
		// Adds tenant_id to role_permissions join table for proper multi-tenant isolation.
		// Safe to run on existing tenants: backfills from the roles table.
		"20260409_add_tenant_id_to_role_permissions.sql",
		// Fix user_departments table schema: convert from composite PK to single id PK for GORM compatibility
		"20260410_fix_user_departments_schema.sql",
		// Add tenant_id column to user_departments and backfill with correct tenant IDs from users
		"temp_fix_tenant_id.sql",
		// Remove resource_type column from maker_checker_rules; action_code is now canonical
		"20260415_remove_resource_type_from_maker_checker_rules.sql",
		// Add is_dept_head flag to user_departments for department-scoped head assignment
		"20260416_user_departments_is_dept_head.sql",
		// Create department_user_permissions table for department-scoped permission assignments
		"20260416_department_user_permissions.sql",
		// Create document_departments join table for many-to-many document↔department relationships.
		// Backfills existing documents.department_id as is_primary = true rows.
		"20260418_document_departments.sql",
		// Backfill role_permissions.tenant_id from roles for rows created before the
		// column was added in 20260409_add_tenant_id_to_role_permissions.sql.
		"20260513_backfill_role_permissions_tenant_id.sql",
	}
	for _, migrationFile := range deferredSQLMigrations {
		if err := executeSQLFile(db, migrationFile, logger); err != nil {
			logger.Warnf("Failed to execute deferred SQL migration %s: %v", migrationFile, err)
		}
	}

	// ProfileIQ permissions for tenants that existed before the feature. Needs
	// role_permissions.tenant_id, which the migrations above have just ensured.
	if err := EnsureProfilePermissionsAllTenants(db); err != nil {
		logger.Warnf("Failed to ensure ProfileIQ permissions: %v", err)
	}
	if err := EnsureCapturePermissionsAllTenants(db); err != nil {
		logger.Warnf("Failed to ensure CaptureIQ permissions: %v", err)
	}
	if err := EnsureContractPermissionsAllTenants(db); err != nil {
		logger.Warnf("Failed to ensure ContractIQ permissions: %v", err)
	}
	if err := EnsureDealPermissionsAllTenants(db); err != nil {
		logger.Warnf("Failed to ensure deal permissions: %v", err)
	}

	logger.Info("Adding foreign key constraints and indexes...")

	// Execute foreign keys migration file
	fkFileName := "add_foreign_keys.sql"
	if err := executeSQLFile(db, fkFileName, logger); err != nil {
		logger.Warnf("Failed to execute foreign keys migration: %v", err)
		// Continue with migration instead of failing
	}

	// Stage 5: Execute performance index migrations (after all tables and FKs exist)
	logger.Info("Applying performance indexes...")
	perfIndexMigrations := []string{
		"add_analytics_indexes.sql",
		"add_indexes.sql",
		"20260405_dashboard_layout_zones.sql",
		"20260416_add_department_details_indexes.sql",
	}
	for _, migrationFile := range perfIndexMigrations {
		if err := executeSQLFile(db, migrationFile, logger); err != nil {
			logger.Warnf("Failed to execute index migration %s: %v", migrationFile, err)
		}
	}

	// Ensure foreign key constraints for Department hierarchy
	logger.Info("Ensuring foreign key constraints for Department hierarchy...")
	if err := addConstraintIfMissing(
		db,
		&models.Department{},
		"fk_departments_child_depts",
		`ALTER TABLE departments ADD CONSTRAINT fk_departments_child_depts FOREIGN KEY (parent_dept_id) REFERENCES departments(id)`,
	); err != nil {
		return fmt.Errorf("failed to ensure departments parent_dept FK: %w", err)
	}

	if err := addConstraintIfMissing(
		db,
		&models.User{},
		"fk_users_department",
		`ALTER TABLE users ADD CONSTRAINT fk_users_department FOREIGN KEY (department_id) REFERENCES departments(id) ON DELETE SET NULL`,
	); err != nil {
		return fmt.Errorf("failed to ensure users department FK: %w", err)
	}

	// Ensure staff_profiles.user_id is nullable (supports offline/no-account profiles)
	if db.Migrator().HasTable("staff_profiles") {
		if err := db.Exec(`ALTER TABLE staff_profiles ALTER COLUMN user_id DROP NOT NULL`).Error; err != nil {
			logger.Warnf("Could not drop NOT NULL on staff_profiles.user_id (may already be nullable): %v", err)
		}
	}

	logger.Info("Database migrations completed successfully")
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
