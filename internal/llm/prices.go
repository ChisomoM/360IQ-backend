package llm

import (
	"math"
	"sync"
	"time"

	"go.uber.org/zap"
)

// microUSDPerWebSearch is 10 USD per 1,000 searches. Web fetch has no fee
// beyond tokens.
const microUSDPerWebSearch = 10_000

// priceEntry is a model price in USD per million tokens, effective from From.
// When LongInputThreshold is set and a call's prompt (input plus cache tokens)
// exceeds it, the Long* prices apply to the whole call.
type priceEntry struct {
	Model             string
	From              time.Time
	InputPerMTok      float64
	OutputPerMTok     float64
	CacheReadPerMTok  float64
	CacheWritePerMTok float64

	LongInputThreshold    int64
	LongInputPerMTok      float64
	LongOutputPerMTok     float64
	LongCacheReadPerMTok  float64
	LongCacheWritePerMTok float64
}

var priceStart = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

var defaultPriceTable = []priceEntry{
	{Model: "claude-opus-5-5", From: priceStart, InputPerMTok: 4, OutputPerMTok: 20, CacheReadPerMTok: 0.20,
		CacheWritePerMTok: 4 * 1.25}, // verify against the pricing page
	{Model: "claude-sonnet-5-5", From: priceStart, InputPerMTok: 2, OutputPerMTok: 10, CacheReadPerMTok: 0.10,
		CacheWritePerMTok: 2 * 1.25}, // verify against the pricing page
	{Model: "claude-haiku-5-5", From: priceStart, InputPerMTok: 0.10, OutputPerMTok: 0.50,
		CacheReadPerMTok:   0.10 * 0.1,  // verify against the pricing page
		CacheWritePerMTok:  0.10 * 1.25, // verify against the pricing page
		LongInputThreshold: 100_000, LongInputPerMTok: 0.50, LongOutputPerMTok: 2.50,
		LongCacheReadPerMTok:  0.50 * 0.1,  // verify against the pricing page
		LongCacheWritePerMTok: 0.50 * 1.25, // verify against the pricing page
	},
	{Model: "claude-sonnet-4-6", From: priceStart, InputPerMTok: 3, OutputPerMTok: 15, CacheReadPerMTok: 0.30,
		CacheWritePerMTok: 3 * 1.25}, // verify against the pricing page
}

// StaticPrices implements PriceTable from a dated in-code table.
type StaticPrices struct {
	// Log receives a one-time warning per unknown model. Optional.
	Log *zap.SugaredLogger

	entries []priceEntry
	warned  sync.Map
}

var _ PriceTable = (*StaticPrices)(nil)

// NewStaticPrices returns the default price table.
func NewStaticPrices(log *zap.SugaredLogger) *StaticPrices {
	return &StaticPrices{Log: log, entries: defaultPriceTable}
}

// Cost returns the cost of u in micro-USD, rounded to nearest. Unknown models
// cost 0.
func (p *StaticPrices) Cost(model string, u Usage, at time.Time) int64 {
	entries := p.entries
	if entries == nil {
		entries = defaultPriceTable
	}
	var best *priceEntry
	for i := range entries {
		e := &entries[i]
		if e.Model != model || e.From.After(at) {
			continue
		}
		if best == nil || e.From.After(best.From) {
			best = e
		}
	}
	search := float64(u.WebSearches * microUSDPerWebSearch)
	if best == nil {
		if p.Log != nil {
			if _, seen := p.warned.LoadOrStore(model, true); !seen {
				p.Log.Warnw("no price for model; cost recorded as 0", "model", model)
			}
		}
		return int64(search)
	}
	in, out, cr, cw := best.InputPerMTok, best.OutputPerMTok, best.CacheReadPerMTok, best.CacheWritePerMTok
	if best.LongInputThreshold > 0 && u.InputTokens+u.CacheReadTokens+u.CacheWriteTokens > best.LongInputThreshold {
		in, out, cr, cw = best.LongInputPerMTok, best.LongOutputPerMTok, best.LongCacheReadPerMTok, best.LongCacheWritePerMTok
	}
	// USD per million tokens times tokens equals micro-USD.
	micro := float64(u.InputTokens)*in + float64(u.OutputTokens)*out +
		float64(u.CacheReadTokens)*cr + float64(u.CacheWriteTokens)*cw + search
	return int64(math.Round(micro))
}
