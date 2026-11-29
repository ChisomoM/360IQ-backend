package llm

import (
	"context"
	"testing"
	"time"

	"backend/internal/testdb"
	"backend/models"

	"github.com/google/uuid"
)

func TestLedgerRecord(t *testing.T) {
	db := testdb.Open(t)
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate twice: %v", err)
	}
	l := NewDBLedger(db, nil)
	uid := uuid.New()
	l.Record(context.Background(), CallRecord{
		Meta:      CallMeta{TenantID: "t1", UserID: &uid, Feature: "research"},
		Model:     "claude-sonnet-5-5",
		Usage:     Usage{InputTokens: 10, OutputTokens: 5, CostMicroUSD: 70},
		ErrorKind: KindRetryable,
		Duration:  1500 * time.Millisecond,
		At:        time.Now(),
	})
	l.Record(context.Background(), CallRecord{Model: "m"}) // empty tenant becomes "system"

	var rows []models.AICall
	if err := db.Order("created_at").Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows %d", len(rows))
	}
	var first, sys *models.AICall
	for i := range rows {
		if rows[i].TenantID == "t1" {
			first = &rows[i]
		} else if rows[i].TenantID == "system" {
			sys = &rows[i]
		}
	}
	if first == nil || sys == nil {
		t.Fatalf("tenants not as expected: %+v", rows)
	}
	if first.CostMicroUSD != 70 || first.DurationMillis != 1500 || first.ErrorKind != "retryable" || first.UserID == nil || *first.UserID != uid {
		t.Fatalf("bad row %+v", first)
	}
}

func TestLedgerSwallowsErrors(t *testing.T) {
	db := testdb.Open(t) // no migration: the table does not exist
	NewDBLedger(db, nil).Record(context.Background(), CallRecord{Model: "m"})
}
