package llm

import (
	"context"
	"time"

	"backend/models"

	"go.uber.org/zap"
	"gorm.io/gorm"
)

const (
	ledgerTimeout   = 2 * time.Second
	systemTenantID  = "system"
	ledgerLogReason = "ai ledger insert failed"
)

// DBLedger stores call records in the ai_calls table.
type DBLedger struct {
	db  *gorm.DB
	log *zap.SugaredLogger
}

var _ Ledger = (*DBLedger)(nil)

// NewDBLedger returns a ledger backed by db. log may be nil.
func NewDBLedger(db *gorm.DB, log *zap.SugaredLogger) *DBLedger {
	if log == nil {
		log = zap.NewNop().Sugar()
	}
	return &DBLedger{db: db, log: log}
}

// Record inserts one row. It never panics and never returns an error: storage
// failures are logged (without content) and dropped.
func (l *DBLedger) Record(ctx context.Context, rec CallRecord) {
	defer func() {
		if r := recover(); r != nil {
			l.log.Warnw(ledgerLogReason, "panic", true)
		}
	}()
	if l == nil || l.db == nil {
		return
	}
	tenant := rec.Meta.TenantID
	if tenant == "" {
		tenant = systemTenantID
	}
	at := rec.At
	if at.IsZero() {
		at = time.Now()
	}
	row := models.AICall{
		TenantBaseModel:  models.TenantBaseModel{TenantID: tenant},
		UserID:           rec.Meta.UserID,
		Feature:          rec.Meta.Feature,
		RunID:            rec.Meta.RunID,
		Model:            rec.Model,
		FellBack:         rec.FellBack,
		InputTokens:      rec.Usage.InputTokens,
		OutputTokens:     rec.Usage.OutputTokens,
		CacheReadTokens:  rec.Usage.CacheReadTokens,
		CacheWriteTokens: rec.Usage.CacheWriteTokens,
		WebSearches:      rec.Usage.WebSearches,
		WebFetches:       rec.Usage.WebFetches,
		CostMicroUSD:     rec.Usage.CostMicroUSD,
		ErrorKind:        string(rec.ErrorKind),
		DurationMillis:   rec.Duration.Milliseconds(),
		At:               at,
	}
	// Detach from the caller's cancellation: a cancelled call still gets a row.
	c, cancel := context.WithTimeout(context.WithoutCancel(ctx), ledgerTimeout)
	defer cancel()
	if err := l.db.Session(&gorm.Session{NewDB: true}).WithContext(c).Create(&row).Error; err != nil {
		l.log.Warnw(ledgerLogReason, "feature", rec.Meta.Feature, "model", rec.Model, "error", err.Error())
	}
}
