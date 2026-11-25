package db

import (
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Two roles: the migration role creates a table, the app role has no access
// until GrantAppRole runs; tables created afterwards are covered by default privileges.
func TestGrantAppRoleGivesAppRolePrivileges(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set")
	}
	mig, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := mig.DB()
	sqlDB.SetMaxOpenConns(1) // one session so SET ROLE and cleanup are predictable
	id := strings.ReplaceAll(uuid.NewString(), "-", "")[:8]
	app, tbl, tbl2 := "t_app_"+id, "t_grant_"+id, "t_grant2_"+id
	if err := mig.Exec("CREATE ROLE " + app + " NOLOGIN").Error; err != nil {
		t.Skip("cannot create role: " + err.Error())
	}
	t.Cleanup(func() {
		mig.Exec("RESET ROLE")
		mig.Exec("DROP TABLE IF EXISTS " + tbl + ", " + tbl2)
		mig.Exec("ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON TABLES FROM " + app)
		mig.Exec("ALTER DEFAULT PRIVILEGES IN SCHEMA public REVOKE ALL ON SEQUENCES FROM " + app)
		mig.Exec("DROP OWNED BY " + app)
		mig.Exec("DROP ROLE " + app)
	})
	if err := mig.Exec("CREATE TABLE " + tbl + " (id serial primary key, v text)").Error; err != nil {
		t.Fatal(err)
	}
	asApp := func(q string) error {
		if err := mig.Exec("SET ROLE " + app).Error; err != nil {
			t.Fatal(err)
		}
		defer mig.Exec("RESET ROLE")
		return mig.Exec(q).Error
	}
	if err := asApp("INSERT INTO " + tbl + " (v) VALUES ('x')"); err == nil {
		t.Fatal("setup: the app role must have no privilege before the grant")
	}
	if err := GrantAppRole(mig, app); err != nil {
		t.Fatal(err)
	}
	if err := asApp("INSERT INTO " + tbl + " (v) VALUES ('x')"); err != nil {
		t.Fatalf("insert (needs the sequence too) after grant: %v", err)
	}
	if err := asApp("DELETE FROM " + tbl); err != nil {
		t.Fatalf("delete: %v", err)
	}
	// a table created later is covered by default privileges
	if err := mig.Exec("CREATE TABLE " + tbl2 + " (id serial primary key)").Error; err != nil {
		t.Fatal(err)
	}
	if err := asApp("INSERT INTO " + tbl2 + " DEFAULT VALUES"); err != nil {
		t.Fatalf("later table: %v", err)
	}
	// no-ops: the migration role itself, a missing role, an empty name; and safe quoting
	var cur string
	mig.Raw("SELECT current_user").Scan(&cur)
	for _, name := range []string{cur, "", "no_such_role_" + id} {
		if err := GrantAppRole(mig, name); err != nil {
			t.Errorf("%q: %v", name, err)
		}
	}
	if quoteIdent(`a"b`) != `"a""b"` {
		t.Error("quoting")
	}
}
