package models

import (
	"time"

	"github.com/google/uuid"
)

// AICall is one row of the model-call ledger. It holds usage and cost only,
// never prompt or response content. The (tenant_id, at) index is created by
// llm.Migrate.
type AICall struct {
	TenantBaseModel
	UserID           *uuid.UUID `json:"user_id,omitempty" gorm:"type:uuid"`
	Feature          string     `json:"feature" gorm:"index"`
	RunID            *uuid.UUID `json:"run_id,omitempty" gorm:"type:uuid;index"`
	Model            string     `json:"model"`
	FellBack         bool       `json:"fell_back"`
	InputTokens      int64      `json:"input_tokens"`
	OutputTokens     int64      `json:"output_tokens"`
	CacheReadTokens  int64      `json:"cache_read_tokens"`
	CacheWriteTokens int64      `json:"cache_write_tokens"`
	WebSearches      int64      `json:"web_searches"`
	WebFetches       int64      `json:"web_fetches"`
	CostMicroUSD     int64      `json:"cost_micro_usd"`
	ErrorKind        string     `json:"error_kind"`
	DurationMillis   int64      `json:"duration_millis"`
	At               time.Time  `json:"at" gorm:"index"`
}

func (AICall) TableName() string { return "ai_calls" }
