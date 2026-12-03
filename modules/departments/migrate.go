package departments

import (
	"fmt"

	"backend/models"

	"gorm.io/gorm"
)

// Migrate makes sure the department tables have what this module reads. It is
// idempotent and runs after db.RunMigrations.
//
// user_departments starts life as the join table of User.Departments (only
// user_id and department_id), and gorm does not add the UserDepartment columns
// to it afterwards. In production the SQL migrations add them; this does the same
// on any database, so the module works without depending on those files.
func Migrate(db *gorm.DB) error {
	if err := db.AutoMigrate(&models.Department{}, &models.UserDepartment{}, &models.DepartmentUserPermission{}); err != nil {
		return fmt.Errorf("departments automigrate: %w", err)
	}
	for _, stmt := range []string{
		`ALTER TABLE user_departments ADD COLUMN IF NOT EXISTS id uuid NOT NULL DEFAULT gen_random_uuid()`,
		`ALTER TABLE user_departments ADD COLUMN IF NOT EXISTS tenant_id text NOT NULL DEFAULT ''`,
		`ALTER TABLE user_departments ADD COLUMN IF NOT EXISTS created_at timestamptz DEFAULT now()`,
		`ALTER TABLE user_departments ADD COLUMN IF NOT EXISTS updated_at timestamptz DEFAULT now()`,
		`ALTER TABLE user_departments ADD COLUMN IF NOT EXISTS deleted_at timestamptz`,
		`ALTER TABLE user_departments ADD COLUMN IF NOT EXISTS is_dept_head boolean NOT NULL DEFAULT false`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_user_departments_tenant_user_dept ON user_departments (tenant_id, user_id, department_id)`,
		`CREATE INDEX IF NOT EXISTS ix_user_departments_dept ON user_departments (tenant_id, department_id, created_at DESC)`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			return fmt.Errorf("departments migrate: %w", err)
		}
	}
	return nil
}
