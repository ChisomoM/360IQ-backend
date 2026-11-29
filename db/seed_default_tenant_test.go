package db_test

import (
	"strings"
	"os"
	"testing"

	"backend/db"
	"backend/internal/testdb"
	config "backend/pkg"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

// L8: seeding the default tenant when DEFAULT_TENANT_ID is a slug ("dims") on the production schema.
func TestSeedWithSlugDefaultTenant(t *testing.T) {
	wd, _ := os.Getwd()
	_ = wd
	gdb := testdb.OpenProduction(t)
	if err := db.MigrateDB(gdb, zap.NewNop().Sugar()); err != nil {
		t.Fatal(err)
	}
	core, logs := observer.New(zap.WarnLevel)
	log := zap.New(core).Sugar()
	cfg := &config.Config{DefaultTenantID: "dims", SeedAdminEmail: "seed@dims.example", SeedAdminPassword: "seed-password-1"}
	err := db.Seed(gdb, cfg, log)
	if err == nil || !strings.Contains(err.Error(), "DEFAULT_TENANT_ID") {
		t.Fatalf("a slug default tenant must fail with an actionable message, got %v", err)
	}
	for _, e := range logs.All() {
		t.Errorf("no half-done seed warnings expected: %s", e.Message)
	}
}
