package deals

import (
	"errors"
	"testing"
	"time"
)

func TestFormatPutsTheCodeFirst(t *testing.T) {
	for _, c := range []struct {
		cur   string
		minor int64
		want  string
	}{
		{"ZMW", 120000000, "ZMW 1,200,000"},
		{"USD", 4000000, "USD 40,000"},
		{"USD", 4000050, "USD 40,000.50"},
		{"EUR", 99, "EUR 0.99"},
		{"CNY", 100000, "CNY 1,000"},
		{"GBP", 0, "GBP 0"},
	} {
		if got := FormatMinor(c.cur, c.minor); got != c.want {
			t.Errorf("FormatMinor(%s, %d) = %q, want %q", c.cur, c.minor, got, c.want)
		}
	}
	if got := SignalValue("ZMW", 120000005); got != "ZMW 1200000.05" {
		t.Errorf("signal value: %s", got)
	}
}

func TestToMinor(t *testing.T) {
	if m, err := ToMinor(40000.5); err != nil || m != 4000050 {
		t.Errorf("40000.5: %d %v", m, err)
	}
	if m, err := ToMinor(0.29); err != nil || m != 29 {
		t.Errorf("0.29: %d %v", m, err)
	}
	for _, bad := range []float64{-1, 1.005, 2e13} {
		if _, err := ToMinor(bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("%v accepted", bad)
		}
	}
}

func TestRateBookUsesTheRateInEffect(t *testing.T) {
	d := func(s string) time.Time { t, _ := time.Parse("2006-01-02", s); return t }
	b := NewRateBook("ZMW", map[string][]RateEntry{"USD": {{d("2026-10-01"), 20}, {d("2026-11-01"), 30}}})
	if v, ok := b.Convert("USD", 100, d("2026-10-20")); !ok || v != 20 {
		t.Errorf("October: %v", v)
	}
	if v, ok := b.Convert("USD", 100, d("2026-11-20")); !ok || v != 30 {
		t.Errorf("November: %v", v)
	}
	if _, ok := b.Convert("USD", 100, d("2026-09-20")); ok {
		t.Error("no rate before the first one")
	}
	if v, _ := b.Convert("ZMW", 250, d("2000-01-01")); v != 2.5 {
		t.Error("the base currency is 1")
	}
	if s := b.Stale([]string{"USD", "ZMW", "GBP"}, d("2026-11-20")); len(s) != 1 || s[0] != "GBP" {
		t.Errorf("stale: %v", s)
	}
	if s := b.Stale([]string{"USD"}, d("2026-12-15")); len(s) != 1 {
		t.Errorf("a 44-day-old rate is stale: %v", s)
	}
}

func TestGateCleaning(t *testing.T) {
	g, err := cleanGate([]string{"next_step", "value", "value"}, KindOpen)
	if err != nil || len(g) != 2 || g[0] != "value" {
		t.Errorf("ordered and unique: %v %v", g, err)
	}
	if _, err := cleanGate([]string{"loss_reason"}, KindOpen); err == nil {
		t.Error("only Lost may require a loss reason")
	}
	if g, _ := cleanGate(nil, KindLost); len(g) != 1 || g[0] != "loss_reason" {
		t.Errorf("Lost always requires it: %v", g)
	}
	if _, err := cleanGate([]string{"budget"}, KindOpen); err == nil {
		t.Error("unknown field refused")
	}
}

func TestDaysAreCountedInLusaka(t *testing.T) {
	// 23:30 UTC on 1 Nov is 01:30 on 2 Nov in Lusaka
	a := time.Date(2026, 11, 1, 23, 30, 0, 0, time.UTC)
	b := time.Date(2026, 11, 2, 21, 0, 0, 0, time.UTC)
	if n := daysBetween(a, b); n != 0 {
		t.Errorf("same Lusaka day: %d", n)
	}
}
