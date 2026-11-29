package agents

import (
	"testing"
	"time"
)

func TestRPageDate(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	cases := map[string]string{
		"April 30, 2025": "2025-04-30",
		"Apr 3, 2024":    "2024-04-03",
		"2023-01-15":     "2023-01-15",
		"3 days ago":     "2026-11-26",
		"1 week ago":     "2026-11-22",
		"2 months ago":   "2026-09-29",
		"1 year ago":     "2025-11-29",
		"5 hours ago":    "2026-11-29",
		"":               "",
		"yesterday-ish":  "",
		"9999 years ago": "",
	}
	for in, want := range cases {
		got := ""
		if d := rPageDate(in, now); d != nil {
			got = d.Format("2006-01-02")
		}
		if got != want {
			t.Errorf("rPageDate(%q) = %q, want %q", in, got, want)
		}
	}
}
