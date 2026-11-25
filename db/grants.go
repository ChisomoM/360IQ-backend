package db

import (
	"fmt"
	"log"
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
	stmts := []string{
		fmt.Sprintf("GRANT USAGE ON SCHEMA public TO %s", r),
		fmt.Sprintf("ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO %s", r),
		fmt.Sprintf("ALTER DEFAULT PRIVILEGES IN SCHEMA public GRANT USAGE, SELECT ON SEQUENCES TO %s", r),
	}
	for _, stmt := range stmts {
		if err := migrationDB.Exec(stmt).Error; err != nil {
			return fmt.Errorf("grant to app role: %w", err)
		}
	}
	// Only objects the migration role owns can be granted on. Others are logged, never fatal:
	// another owner (a superuser-created table, an extension) is that owner's to grant.
	var tables []struct{ Name string }
	migrationDB.Raw(`SELECT c.relname AS name FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'public' AND c.relkind IN ('r','p') AND pg_get_userbyid(c.relowner) = current_user`).Scan(&tables)
	for _, t := range tables {
		priv := "SELECT, INSERT, UPDATE, DELETE"
		if t.Name == "audit_logs" {
			priv = "SELECT, INSERT" // the audit trail is append-only for the application
		}
		if err := migrationDB.Exec(fmt.Sprintf("GRANT %s ON %s TO %s", priv, quoteIdent(t.Name), r)).Error; err != nil {
			log.Printf("[Migrations] could not grant on table %s to the app role: %v", t.Name, err)
		}
	}
	var seqs []struct{ Name string }
	migrationDB.Raw(`SELECT c.relname AS name FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'public' AND c.relkind = 'S' AND pg_get_userbyid(c.relowner) = current_user`).Scan(&seqs)
	for _, q := range seqs {
		if err := migrationDB.Exec(fmt.Sprintf("GRANT USAGE, SELECT ON SEQUENCE %s TO %s", quoteIdent(q.Name), r)).Error; err != nil {
			log.Printf("[Migrations] could not grant on sequence %s to the app role: %v", q.Name, err)
		}
	}
	var notOwned int64
	migrationDB.Raw(`SELECT COUNT(*) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'public' AND c.relkind IN ('r','p') AND pg_get_userbyid(c.relowner) <> current_user`).Scan(&notOwned)
	if notOwned > 0 {
		log.Printf("[Migrations] %d public tables are owned by another role and were not granted to the app role", notOwned)
	}
	return nil
}
