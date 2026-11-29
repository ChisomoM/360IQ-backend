package llm

import (
	"testing"
	"time"
)

func TestPriceSonnet(t *testing.T) {
	p := NewStaticPrices(nil)
	at := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	// 1M in at 2 + 1M out at 10 = 12 USD
	got := p.Cost("claude-sonnet-5-5", Usage{InputTokens: 1_000_000, OutputTokens: 1_000_000}, at)
	if got != 12_000_000 {
		t.Fatalf("got %d", got)
	}
}

func TestPriceCacheAndSearch(t *testing.T) {
	p := NewStaticPrices(nil)
	at := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	got := p.Cost("claude-opus-5-5", Usage{CacheReadTokens: 1_000_000, WebSearches: 3, WebFetches: 5}, at)
	if want := int64(200_000 + 30_000); got != want {
		t.Fatalf("got %d want %d", got, want)
	}
}

func TestPriceHaikuTier(t *testing.T) {
	p := NewStaticPrices(nil)
	at := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	short := p.Cost("claude-haiku-5-5", Usage{InputTokens: 100_000, OutputTokens: 1_000}, at)
	if want := int64(10_000 + 500); short != want {
		t.Fatalf("short got %d want %d", short, want)
	}
	long := p.Cost("claude-haiku-5-5", Usage{InputTokens: 200_000, OutputTokens: 1_000}, at)
	if want := int64(100_000 + 2_500); long != want {
		t.Fatalf("long got %d want %d", long, want)
	}
}

func TestPriceRounding(t *testing.T) {
	p := NewStaticPrices(nil)
	at := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	// 3 tokens at 0.10 = 0.3 micro-USD rounds to 0; 5 tokens = 0.5 rounds to 1
	if got := p.Cost("claude-haiku-5-5", Usage{InputTokens: 3}, at); got != 0 {
		t.Fatalf("got %d", got)
	}
	if got := p.Cost("claude-haiku-5-5", Usage{InputTokens: 6}, at); got != 1 {
		t.Fatalf("got %d", got)
	}
}

func TestPriceUnknownModelAndDates(t *testing.T) {
	p := NewStaticPrices(nil)
	at := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	if got := p.Cost("nope", Usage{InputTokens: 1_000_000}, at); got != 0 {
		t.Fatalf("unknown model cost %d", got)
	}
	if got := p.Cost("claude-sonnet-5-5", Usage{InputTokens: 1_000_000}, time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)); got != 0 {
		t.Fatalf("before first entry cost %d", got)
	}
	// latest From <= at wins
	p.entries = []priceEntry{
		{Model: "m", From: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), InputPerMTok: 1},
		{Model: "m", From: time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC), InputPerMTok: 2},
	}
	if got := p.Cost("m", Usage{InputTokens: 1_000_000}, time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)); got != 1_000_000 {
		t.Fatalf("early got %d", got)
	}
	if got := p.Cost("m", Usage{InputTokens: 1_000_000}, time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)); got != 2_000_000 {
		t.Fatalf("late got %d", got)
	}
}
