package db

import (
	"strings"
	"testing"

	config "backend/pkg"
)

func baseCfg() *config.Config {
	return &config.Config{
		DBHost:               "127.0.0.1",
		DBPort:               "5432",
		DBUsername:           "u",
		DBPassword:           "p",
		Env:                  "development",
		DBStatementTimeoutMs: 30000,
	}
}

func TestBuildDSN_IncludesStatementTimeout(t *testing.T) {
	dsn := buildDSN(baseCfg(), "dims_main", "u", "p")
	if !strings.Contains(dsn, "statement_timeout=30000") {
		t.Fatalf("DSN missing statement_timeout: %s", dsn)
	}
}

func TestBuildDSN_HonoursCustomTimeout(t *testing.T) {
	cfg := baseCfg()
	cfg.DBStatementTimeoutMs = 5000
	dsn := buildDSN(cfg, "dims_main", "u", "p")
	if !strings.Contains(dsn, "statement_timeout=5000") {
		t.Fatalf("custom timeout not in DSN: %s", dsn)
	}
}

func TestBuildDSN_FallsBackToDefaultTimeout(t *testing.T) {
	// A zero or unset timeout in config must not produce
	// "statement_timeout=0" — that would disable the timeout entirely.
	cfg := baseCfg()
	cfg.DBStatementTimeoutMs = 0
	dsn := buildDSN(cfg, "dims_main", "u", "p")
	if !strings.Contains(dsn, "statement_timeout=30000") {
		t.Fatalf("zero timeout should fall back to 30000: %s", dsn)
	}
}

func TestBuildDSN_SSLModeFollowsEnv(t *testing.T) {
	devDSN := buildDSN(baseCfg(), "dims_main", "u", "p")
	if !strings.Contains(devDSN, "sslmode=disable") {
		t.Fatalf("dev env should use sslmode=disable: %s", devDSN)
	}

	prodCfg := baseCfg()
	prodCfg.Env = "production"
	prodDSN := buildDSN(prodCfg, "dims_main", "u", "p")
	if !strings.Contains(prodDSN, "sslmode=require") {
		t.Fatalf("prod env should use sslmode=require: %s", prodDSN)
	}
}

func TestBuildDSN_EmbedsCredentialsAndDB(t *testing.T) {
	dsn := buildDSN(baseCfg(), "tenant_db", "u", "p")
	for _, expected := range []string{"u:p", "127.0.0.1:5432", "/tenant_db"} {
		if !strings.Contains(dsn, expected) {
			t.Fatalf("DSN missing %q: %s", expected, dsn)
		}
	}
}

func TestBuildDSN_AppUserCredentials(t *testing.T) {
	cfg := baseCfg()
	cfg.DBAppUsername = "dims_app_user"
	cfg.DBAppPassword = "app_secret"
	u, pw := resolveAppCreds(cfg)
	dsn := buildDSN(cfg, "dims_main", u, pw)
	if !strings.Contains(dsn, "dims_app_user:app_secret") {
		t.Fatalf("app user creds not in DSN: %s", dsn)
	}
}

func TestBuildDSN_AppUserFallsBackToLegacy(t *testing.T) {
	// When DB_APP_USERNAME is unset, resolveAppCreds must use DBUsername.
	cfg := baseCfg() // DBAppUsername == ""
	u, pw := resolveAppCreds(cfg)
	if u != "u" || pw != "p" {
		t.Fatalf("expected legacy fallback u/p, got %s/%s", u, pw)
	}
}

func TestBuildDSN_MigrationUserCredentials(t *testing.T) {
	cfg := baseCfg()
	cfg.DBMigrationUsername = "dims_migration_user"
	cfg.DBMigrationPassword = "migration_secret"
	u, pw := resolveMigrationCreds(cfg)
	if u != "dims_migration_user" || pw != "migration_secret" {
		t.Fatalf("migration creds not resolved correctly: %s/%s", u, pw)
	}
}

func TestBuildDSN_MigrationUserFallsBackToLegacy(t *testing.T) {
	cfg := baseCfg() // DBMigrationUsername == ""
	u, pw := resolveMigrationCreds(cfg)
	if u != "u" || pw != "p" {
		t.Fatalf("expected legacy fallback u/p, got %s/%s", u, pw)
	}
}
