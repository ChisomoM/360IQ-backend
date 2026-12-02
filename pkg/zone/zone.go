// Package zone holds the business time zone. 360IQ serves Zambia, so "today",
// days in a stage and times written on documents are counted in Lusaka, not UTC.
package zone

import "time"

// Lusaka is Africa/Lusaka, or a fixed UTC+2 when the zone database is missing
// (Zambia has no daylight saving, so the two never differ).
var Lusaka = func() *time.Location {
	if l, err := time.LoadLocation("Africa/Lusaka"); err == nil {
		return l
	}
	return time.FixedZone("CAT", 2*60*60)
}()

// DayOf is the calendar day of t in Lusaka, as midnight UTC.
func DayOf(t time.Time) time.Time {
	l := t.In(Lusaka)
	return time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, time.UTC)
}
