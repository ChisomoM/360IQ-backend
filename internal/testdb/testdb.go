// Package testdb gives tests an isolated PostgreSQL schema.
//
// Tests read the connection string from TEST_DATABASE_URL, or from the same key
// in .env.test next to go.mod, and are skipped when neither is set. Point it at
// a throwaway server, never at a real database: every call creates a schema
// named t_<random> and drops it when the test ends.
package testdb

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"backend/models"

	"github.com/google/uuid"
	"github.com/joho/godotenv"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// URL returns the test connection string or skips the test.
func URL(t *testing.T) string {
	t.Helper()
	u := os.Getenv("TEST_DATABASE_URL")
	if u == "" {
		u = fromEnvFile()
	}
	if u == "" {
		t.Skip("TEST_DATABASE_URL not set; skipping database test")
	}
	return u
}

// fromEnvFile reads TEST_DATABASE_URL from .env.test in the module root. Tests
// run in their package directory, so it walks up to the directory with go.mod.
// The file is read, not loaded: nothing else leaks into the environment.
func fromEnvFile() string {
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			values, err := godotenv.Read(filepath.Join(dir, ".env.test"))
			if err != nil {
				return ""
			}
			return values["TEST_DATABASE_URL"]
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// Open returns a connection whose search_path is a fresh empty schema.
func Open(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := URL(t)
	root, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	schema := "t_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	if err := root.Exec("CREATE SCHEMA " + schema).Error; err != nil {
		t.Fatalf("create schema: %v", err)
	}
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	db, err := gorm.Open(postgres.Open(dsn+sep+"search_path="+schema), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("connect to schema: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(40)
	t.Cleanup(func() {
		sqlDB.Close()
		root.Exec("DROP SCHEMA " + schema + " CASCADE")
		if r, err := root.DB(); err == nil {
			r.Close()
		}
	})
	return db
}

// New returns a schema with the tables ProfileIQ depends on (users, roles,
// permissions, documents, audit log) and the pre-existing account tables.
// Call profiles.Migrate on it to add the ProfileIQ tables.
func New(t *testing.T) *gorm.DB {
	t.Helper()
	db := NewBase(t)
	mustMigrate(t, db, &models.Account{}, &models.BusinessUnit{}, &models.Contact{})
	return db
}

// NewBase is New without the account tables, for tests that create the old
// account/contact schema by hand.
func NewBase(t *testing.T) *gorm.DB {
	t.Helper()
	db := Open(t)
	mustMigrate(t, db, &models.Role{}, &models.Permission{})
	mustMigrate(t, db, &models.Department{})
	mustMigrate(t, db, &models.User{})
	mustMigrate(t, db, &models.UserPermissionOverride{}, &models.UserDepartment{})
	mustMigrate(t, db, &models.Document{}, &models.DocumentDepartment{}, &models.AuditLog{})
	// the migrations create the one-time-work marker table
	if err := db.Exec("CREATE TABLE IF NOT EXISTS schema_markers (name text PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())").Error; err != nil {
		t.Fatalf("schema_markers: %v", err)
	}
	// production adds tenant_id to the join table with a migration
	if err := db.Exec("ALTER TABLE role_permissions ADD COLUMN IF NOT EXISTS tenant_id text").Error; err != nil {
		t.Fatalf("role_permissions.tenant_id: %v", err)
	}
	return db
}

func mustMigrate(t *testing.T, db *gorm.DB, dst ...interface{}) {
	t.Helper()
	if err := db.AutoMigrate(dst...); err != nil {
		t.Fatalf("migrate: %v", err)
	}
}

// User inserts a user in the tenant with the given role slug.
func User(t *testing.T, db *gorm.DB, tenantID, roleSlug string) models.User {
	t.Helper()
	var role models.Role
	if err := db.Where("tenant_id = ? AND slug = ?", tenantID, roleSlug).First(&role).Error; err != nil {
		role = models.Role{TenantID: tenantID, Slug: roleSlug, Name: roleSlug, IsSystem: true}
		if err := db.Create(&role).Error; err != nil {
			t.Fatalf("create role: %v", err)
		}
	}
	u := models.User{
		TenantID: tenantID, Email: fmt.Sprintf("%s-%s@example.com", roleSlug, uuid.NewString()[:8]), PasswordHash: "x",
		RoleSlug: roleSlug, FirstName: "Test", LastName: strings.Title(roleSlug), IsActive: true,
	}
	if err := db.Create(&u).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}
	return u
}

// OpenProduction is Open with the settings production uses when it connects
// (foreign key constraints are not created by AutoMigrate), on a database of its own.
// The SQL migrations look at information_schema without naming a schema, so two
// schemas of one database would see each other's tables; a database per test
// keeps them apart, as in production. Run db.MigrateDB (or RunMigrations) and the
// module migrations on it to get the real schema.
func OpenProduction(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := URL(t)
	root, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	name := "t_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	if err := root.Exec("CREATE DATABASE " + name + " TEMPLATE template0 ENCODING 'UTF8'").Error; err != nil {
		t.Fatalf("create database: %v", err)
	}
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("parse TEST_DATABASE_URL: %v", err)
	}
	u.Path = "/" + name
	db, err := gorm.Open(postgres.Open(u.String()), &gorm.Config{Logger: logger.Discard, DisableForeignKeyConstraintWhenMigrating: true})
	if err != nil {
		t.Fatalf("connect to database: %v", err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(20)
	t.Cleanup(func() {
		sqlDB.Close()
		root.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)")
		if r, err := root.DB(); err == nil {
			r.Close()
		}
	})
	return db
}

// Roles is a database with separate migration and application roles, like production.
type Roles struct {
	Migration *gorm.DB // owns every table; not a superuser
	App       *gorm.DB // no ownership, only what GrantAppRole gives it
	Root      *gorm.DB // the superuser, for setting up odd situations
	AppUser   string
}

// OpenRoles creates a database owned by a non-superuser migration role and an
// application role with no privileges of its own. The caller migrates as Migration,
// runs db.GrantAppRole, and serves requests as App.
func OpenRoles(t *testing.T) *Roles {
	t.Helper()
	dsn := URL(t)
	root, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	id := strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	name, mig, app := "t_"+id, "m_"+id, "a_"+id
	// servers that require passwords need the new roles to have one
	password := strings.ReplaceAll(uuid.NewString(), "-", "")
	for _, q := range []string{
		"CREATE ROLE " + mig + " LOGIN PASSWORD '" + password + "'",
		"CREATE ROLE " + app + " LOGIN PASSWORD '" + password + "'",
		"CREATE DATABASE " + name + " TEMPLATE template0 ENCODING 'UTF8' OWNER " + mig,
	} {
		if err := root.Exec(q).Error; err != nil {
			t.Skipf("cannot create roles or database: %v", err)
		}
	}
	u, _ := url.Parse(dsn)
	connect := func(user *url.Userinfo) *gorm.DB {
		c := *u
		c.Path = "/" + name
		c.User = user
		g, err := gorm.Open(postgres.Open(c.String()), &gorm.Config{Logger: logger.Discard, DisableForeignKeyConstraintWhenMigrating: true})
		if err != nil {
			t.Fatalf("connect as %s: %v", user.Username(), err)
		}
		return g
	}
	admin := connect(u.User)
	admin.Exec("ALTER SCHEMA public OWNER TO " + mig)
	if sqlDB, err := admin.DB(); err == nil {
		sqlDB.Close()
	}
	r := &Roles{
		Migration: connect(url.UserPassword(mig, password)),
		App:       connect(url.UserPassword(app, password)),
		Root:      connect(u.User),
		AppUser:   app,
	}
	t.Cleanup(func() {
		for _, g := range []*gorm.DB{r.Migration, r.App, r.Root} {
			if sqlDB, err := g.DB(); err == nil {
				sqlDB.Close()
			}
		}
		root.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)")
		root.Exec("DROP ROLE IF EXISTS " + mig)
		root.Exec("DROP ROLE IF EXISTS " + app)
		if sqlDB, err := root.DB(); err == nil {
			sqlDB.Close()
		}
	})
	return r
}
