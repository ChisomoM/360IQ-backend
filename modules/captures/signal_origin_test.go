package captures_test

import (
	"testing"
	"time"

	"backend/internal/testdb"
	"backend/models"
	"backend/modules/captures"

	"github.com/google/uuid"
)

func researchSignal(origin uuid.UUID, item string) models.LeadSignal {
	return models.LeadSignal{
		TenantBaseModel: models.TenantBaseModel{TenantID: tenantA},
		OriginKind:      models.SignalOriginResearch, OriginID: origin, ItemID: item,
		SignalType: "NOTE", Field: "note", Value: "found", SourceType: "NOTE",
		CapturedAt: time.Now().UTC(), ConfirmedAt: time.Now().UTC(), ConfirmedBy: uuid.New(),
	}
}

func TestSignalWithoutCaptureAndDuplicateOrigin(t *testing.T) {
	db := testdb.Open(t)
	if err := captures.Migrate(db); err != nil {
		t.Fatal(err)
	}
	origin := uuid.New()
	s := researchSignal(origin, "f1")
	if err := db.Create(&s).Error; err != nil {
		t.Fatalf("insert research signal with nil capture_id: %v", err)
	}
	dup := researchSignal(origin, "f1")
	if err := db.Create(&dup).Error; err == nil {
		t.Fatal("same origin and item inserted twice, want unique violation")
	}
	other := researchSignal(origin, "f2")
	if err := db.Create(&other).Error; err != nil {
		t.Fatalf("different item of the same origin: %v", err)
	}
}

func TestMigrateUpgradesOldLeadSignalsAndIsRepeatable(t *testing.T) {
	db := testdb.Open(t)
	capID := uuid.New()
	for _, stmt := range []string{
		`CREATE TABLE lead_signals (id uuid PRIMARY KEY, tenant_id text NOT NULL, capture_id uuid NOT NULL, item_id text NOT NULL,
			signal_type text NOT NULL, field text NOT NULL, source_type text NOT NULL)`,
		`CREATE UNIQUE INDEX ux_lead_signals_item ON lead_signals (capture_id, item_id)`,
		`INSERT INTO lead_signals (id, tenant_id, capture_id, item_id, signal_type, field, source_type)
			VALUES ('` + uuid.NewString() + `', 'tenant-a', '` + capID.String() + `', 'i1', 'NOTE', 'note', 'NOTE')`,
	} {
		if err := db.Exec(stmt).Error; err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		if err := captures.Migrate(db); err != nil {
			t.Fatalf("migrate run %d: %v", i+1, err)
		}
	}
	var got models.LeadSignal
	if err := db.First(&got).Error; err != nil {
		t.Fatal(err)
	}
	if got.OriginKind != models.SignalOriginCapture || got.OriginID != capID {
		t.Errorf("backfill gave %s %s, want CAPTURE %s", got.OriginKind, got.OriginID, capID)
	}
	var n int64
	db.Raw(`SELECT count(*) FROM pg_indexes WHERE indexname = 'ux_lead_signals_item' AND schemaname = current_schema()`).Scan(&n)
	if n != 0 {
		t.Error("old index ux_lead_signals_item still exists")
	}
}
