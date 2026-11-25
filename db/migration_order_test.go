package db_test

import (
	"testing"

	"backend/db"
	"backend/internal/testdb"
	"backend/modules/captures"
	"backend/modules/profiles"

	"go.uber.org/zap"
)

// TestMigrationsRunInOrderTwiceOnAnEmptyDatabase runs the same sequence as main.go
// (db.MigrateDB, profiles.Migrate, captures.Migrate) on an empty schema, twice.
func TestMigrationsRunInOrderTwiceOnAnEmptyDatabase(t *testing.T) {
	gdb := testdb.Open(t)
	logger := zap.NewNop().Sugar()
	for run := 1; run <= 2; run++ {
		if err := db.MigrateDB(gdb, logger); err != nil {
			t.Fatalf("run %d: MigrateDB: %v", run, err)
		}
		if err := profiles.Migrate(gdb, logger); err != nil {
			t.Fatalf("run %d: profiles.Migrate: %v", run, err)
		}
		if err := captures.Migrate(gdb); err != nil {
			t.Fatalf("run %d: captures.Migrate: %v", run, err)
		}
	}
	for _, table := range []string{"captures", "lead_signals", "contacts", "accounts", "person_company_links"} {
		var n int
		if err := gdb.Raw("SELECT count(*) FROM information_schema.tables WHERE table_schema = current_schema() AND table_name = ?", table).Scan(&n).Error; err != nil || n != 1 {
			t.Errorf("table %s missing after migrations (n=%d err=%v)", table, n, err)
		}
	}
	var idx int
	gdb.Raw("SELECT count(*) FROM pg_indexes WHERE schemaname = current_schema() AND indexname = 'ux_captures_client_key'").Scan(&idx)
	if idx != 1 {
		t.Error("the idempotency index is missing")
	}
}
