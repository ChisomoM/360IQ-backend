package zone

import (
	"testing"
	"time"
)

func TestDayOfCountsInLusaka(t *testing.T) {
	// 23:30 UTC on 1 Dec is already 2 Dec in Zambia
	got := DayOf(time.Date(2026, 12, 1, 23, 30, 0, 0, time.UTC))
	if want := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Errorf("DayOf = %v, want %v", got, want)
	}
}
