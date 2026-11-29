package contracts

import (
	"sort"
	"time"

	"backend/models"
)

// Effective returns the value of a term that counts and whether a person
// confirmed it: an edited or typed value, a confirmed AI value, or else an AI
// value nobody has reviewed yet. Rejected terms never count.
func Effective(t models.ContractTerm) (value string, confirmed bool, counts bool) {
	switch t.Review {
	case ReviewEdited:
		return t.UserValue, true, t.UserValue != ""
	case ReviewConfirmed:
		if t.Source == SourceUser {
			return t.UserValue, true, t.UserValue != ""
		}
		return t.AIValue, true, t.AIValue != ""
	case ReviewPending:
		return t.AIValue, false, t.AIValue != ""
	}
	return "", false, false
}

// pick chooses the value of a single term: a confirmed one first (the latest
// review wins), then the most confident unreviewed AI value.
func pick(terms []models.ContractTerm, key string) (string, bool, bool) {
	var best *models.ContractTerm
	bestConfirmed := false
	for i := range terms {
		t := &terms[i]
		if t.Key != key {
			continue
		}
		v, confirmed, counts := Effective(*t)
		if !counts || v == "" {
			continue
		}
		switch {
		case best == nil:
		case confirmed && !bestConfirmed:
		case confirmed && bestConfirmed && t.ReviewedAt != nil && best.ReviewedAt != nil && t.ReviewedAt.After(*best.ReviewedAt):
		case !confirmed && !bestConfirmed && t.Confidence > best.Confidence:
		default:
			continue
		}
		best, bestConfirmed = t, confirmed
	}
	if best == nil {
		return "", false, false
	}
	v, c, _ := Effective(*best)
	return v, c, true
}

// KeyDates are the dates that follow from a contract's terms.
type KeyDates struct {
	Start          *time.Time
	TermStart      *time.Time // start of the current term: the start date, or the day after the last renewal
	End            *time.Time
	NoticeDeadline *time.Time
	Next           *time.Time
	NextKind       string // NOTICE | EXPIRY | START
	Renewal        string
	Renewed        bool // an automatic renewal has already moved the end date on
	EndWorkedOut   bool // the end date was worked out from the start date and term length
	Confirmed      bool // every value used was confirmed by a person
	Notice         *Duration
}

func dayOf(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
}

// ComputeDates works out the key dates as of today.
func ComputeDates(terms []models.ContractTerm, today time.Time) KeyDates {
	today = dayOf(today)
	var k KeyDates
	confirmed := true
	used := func(c bool) {
		if !c {
			confirmed = false
		}
	}
	if v, c, ok := pick(terms, "start_date"); ok {
		if d, ok := ParseDateValue(v); ok {
			k.Start = &d
			used(c)
		}
	}
	var termLen *Duration
	if v, c, ok := pick(terms, "term_length"); ok {
		if d, ok := ParseDurationValue(v); ok {
			termLen = &d
			if k.Start != nil {
				used(c)
			}
		}
	}
	if v, c, ok := pick(terms, "end_date"); ok {
		if d, ok := ParseDateValue(v); ok {
			k.End = &d
			used(c)
		}
	}
	if k.End == nil && k.Start != nil && termLen != nil {
		// a 12 month term from 1 Jan 2026 ends on 31 Dec 2026; one month from 31 Jan ends on 28 Feb
		e := termLen.After(*k.Start)
		if e.Day() == k.Start.Day() || termLen.Unit == "days" {
			e = e.AddDate(0, 0, -1)
		}
		k.End, k.EndWorkedOut = &e, true
	}
	renewLen := termLen
	if v, c, ok := pick(terms, "renewal_period"); ok {
		if d, ok := ParseDurationValue(v); ok {
			renewLen = &d
			used(c)
		}
	}
	if v, c, ok := pick(terms, "renewal_type"); ok {
		k.Renewal = v
		if v == "AUTO" {
			used(c)
		}
	}
	if v, c, ok := pick(terms, "notice_period"); ok {
		if d, ok := ParseDurationValue(v); ok {
			k.Notice = &d
			used(c)
		}
	}
	// an automatic renewal rolls the end date on by the term length until it is in the future
	if k.End != nil && k.Renewal == "AUTO" && renewLen != nil && k.End.Before(today) {
		e := *k.End
		var ts time.Time
		for i := 0; i < 200 && e.Before(today); i++ {
			ts = e.AddDate(0, 0, 1)
			e = renewLen.After(ts).AddDate(0, 0, -1)
		}
		k.TermStart = &ts
		k.End, k.Renewed = &e, true
	}
	if k.TermStart == nil {
		k.TermStart = k.Start
	}
	if k.End != nil && k.Notice != nil {
		d := k.Notice.Before(*k.End)
		k.NoticeDeadline = &d
	}
	type cand struct {
		t    *time.Time
		kind string
	}
	var next []cand
	if k.Start != nil && k.Start.After(today) {
		next = append(next, cand{k.Start, "START"})
	}
	if k.NoticeDeadline != nil && !k.NoticeDeadline.Before(today) {
		next = append(next, cand{k.NoticeDeadline, "NOTICE"})
	}
	if k.End != nil && !k.End.Before(today) {
		next = append(next, cand{k.End, "EXPIRY"})
	}
	sort.SliceStable(next, func(i, j int) bool { return next[i].t.Before(*next[j].t) })
	if len(next) > 0 {
		k.Next, k.NextKind = next[0].t, next[0].kind
	}
	k.Confirmed = confirmed && k.End != nil
	return k
}

// Statuses shown in the interface, always with a word and an icon.
const (
	StatusReading    = "READING"     // the file is being read
	StatusNeedsTerms = "NEEDS_TERMS" // reading failed: terms are entered by hand
	StatusNoDates    = "NO_DATES"    // no end date is known yet
	StatusUpcoming   = "NOT_STARTED" // starts in the future
	StatusActive     = "ACTIVE"      // running, nothing due soon
	StatusNoticeOpen = "NOTICE_OPEN" // the notice deadline is within NoticeWindowDays
	StatusExpiring   = "EXPIRING"    // ends within ExpiringDays and will not renew by itself
	StatusExpired    = "EXPIRED"     // the end date has passed
	NoticeWindowDays = 60
	ExpiringDays     = 90
)

// StatusLabels are the words for each status.
var StatusLabels = map[string]string{
	StatusReading:    "Reading file",
	StatusNeedsTerms: "Enter terms",
	StatusNoDates:    "Dates needed",
	StatusUpcoming:   "Not started",
	StatusActive:     "Active",
	StatusNoticeOpen: "Notice window open",
	StatusExpiring:   "Expiring",
	StatusExpired:    "Expired",
}

// Status returns the contract's status as of today. It reports facts about
// dates only; it never rates the contract.
func Status(c models.Contract, k KeyDates, hasTerms bool, today time.Time) string {
	today = dayOf(today)
	switch c.Stage {
	case StageQueued, StageReading, StageReadingScan, StageExtracting, StageChecking:
		return StatusReading
	case StageFailed:
		if !hasTerms {
			return StatusNeedsTerms
		}
	}
	if k.End == nil {
		return StatusNoDates
	}
	if k.Start != nil && today.Before(*k.Start) {
		return StatusUpcoming
	}
	if today.After(*k.End) {
		return StatusExpired
	}
	if k.NoticeDeadline != nil && !today.After(*k.NoticeDeadline) && k.NoticeDeadline.Sub(today) <= NoticeWindowDays*24*time.Hour {
		return StatusNoticeOpen
	}
	if k.Renewal != "AUTO" && k.End.Sub(today) <= ExpiringDays*24*time.Hour {
		return StatusExpiring
	}
	return StatusActive
}
