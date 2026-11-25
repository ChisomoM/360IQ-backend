package db

import (
	"fmt"
	"strings"

	"gorm.io/gorm"
)

// quoteIdent quotes a PostgreSQL identifier safely.
func quoteIdent(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

// GrantAppRole gives the application role the privileges it needs on every
// table and sequence in the public schema, and on ones the migration role
// creates later. Tables created by the migration role are owned by it, so the
// app role has nothing on them until this runs. Run it after all migrations.
// It does nothing when the app role is the migration role or does not exist.
// It changes no row-level security policy.
func GrantAppRole(migrationDB *gorm.DB, appUser string) error {
	if appUser == "" {
		return nil
	}
	var current string
	if err := migrationDB.Raw("SELECT current_user").Scan(&current).Error; err != nil {
		return err
	}
	if current == appUser {
		return nil
	}
	var n int64
	if err := migrationDB.Raw("SELECT COUNT(*) FROM pg_roles WHERE rolname = ?", appUser).Scan(&n).Error; err != nil {
		return err
	}
	if n == 0 {
		return nil
	}
	r := quoteIdent(appUser)
	for _, stmt := range []string{
		fmt.Sprintf("GRANT USAGE ON SCHEMA public TO %s", r),
		fmt.Sprintf("GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public TO %s", r),
		fmt.Sprintf("GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA public TO %s", r),
		fmt.Sprintf("ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO %s", r),
		fmt.Sprintf("ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT USAGE, SELECT ON SEQUENCES TO %s", r),
	} {
		if err := migrationDB.Exec(stmt).Error; err != nil {
			return fmt.Errorf("grant to app role: %w", err)
		}
	}
	return nil
}
