package db_test

import (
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
	if err := db.Seed(gdb, cfg, log); err != nil {
		t.Fatalf("Seed with a slug default tenant: %v", err)
	}
	for _, e := range logs.All() {
		t.Errorf("seed warning: %s", e.Message)
	}
}
