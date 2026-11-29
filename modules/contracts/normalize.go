package contracts

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// ---- quote matching ----

// squash lowers text and keeps only letters and digits, so a quote matches the
// file text whatever the spacing, line breaks, hyphenation or quote marks.
func squash(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// minQuoteChars is the shortest squashed quote that is checked; shorter ones match too easily.
const minQuoteChars = 8

// findQuote returns the page (index+1) whose text contains the quote, preferring
// the claimed page. 0 means not found. Files without pages pass one "page".
func findQuote(pages []string, claimed int, quote string) int {
	q := squash(quote)
	if len(q) < minQuoteChars {
		return 0
	}
	if claimed >= 1 && claimed <= len(pages) && strings.Contains(squash(pages[claimed-1]), q) {
		return claimed
	}
	for i, p := range pages {
		if strings.Contains(squash(p), q) {
			return i + 1
		}
	}
	// a quote may run over a page break
	for i := 0; i+1 < len(pages); i++ {
		if strings.Contains(squash(pages[i]+" "+pages[i+1]), q) {
			return i + 1
		}
	}
	return 0
}

// ---- dates ----

var monthNames = map[string]time.Month{
	"january": 1, "jan": 1, "february": 2, "feb": 2, "march": 3, "mar": 3, "april": 4, "apr": 4,
	"may": 5, "june": 6, "jun": 6, "july": 7, "jul": 7, "august": 8, "aug": 8, "september": 9, "sep": 9, "sept": 9,
	"october": 10, "oct": 10, "november": 11, "nov": 11, "december": 12, "dec": 12,
}

const monthAlt = `(january|february|march|april|may|june|july|august|september|october|november|december|jan|feb|mar|apr|jun|jul|aug|sept|sep|oct|nov|dec)\.?`

var (
	reISODate   = regexp.MustCompile(`\b(\d{4})-(\d{1,2})-(\d{1,2})\b`)
	reNumDate   = regexp.MustCompile(`\b(\d{1,2})[/.\-](\d{1,2})[/.\-](\d{4})\b`)
	reDayMonth  = regexp.MustCompile(`(?i)\b(\d{1,2})(?:st|nd|rd|th)?\s+(?:day\s+of\s+)?` + monthAlt + `,?\s+(\d{4})\b`)
	reMonthDay  = regexp.MustCompile(`(?i)\b` + monthAlt + `\s+(\d{1,2})(?:st|nd|rd|th)?,?\s+(\d{4})\b`)
	reValueDate = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
)

func mkDate(y, m, d int) (time.Time, bool) {
	if m < 1 || m > 12 || d < 1 || d > 31 || y < 1900 || y > 2200 {
		return time.Time{}, false
	}
	t := time.Date(y, time.Month(m), d, 0, 0, 0, 0, time.UTC)
	if t.Day() != d { // 31 February and the like
		return time.Time{}, false
	}
	return t, true
}

// ParseDateValue reads a normalised date value (YYYY-MM-DD).
func ParseDateValue(v string) (time.Time, bool) {
	v = strings.TrimSpace(v)
	if !reValueDate.MatchString(v) {
		return time.Time{}, false
	}
	t, err := time.Parse("2006-01-02", v)
	return t, err == nil
}

// datesIn returns every date written in text. Numeric dates are read day first
// (31/12/2026), as written in Zambia; when both readings are valid both are returned.
func datesIn(text string) []time.Time {
	var out []time.Time
	add := func(t time.Time, ok bool) {
		if ok {
			out = append(out, t)
		}
	}
	atoi := func(s string) int { n, _ := strconv.Atoi(s); return n }
	for _, m := range reISODate.FindAllStringSubmatch(text, -1) {
		add(mkDate(atoi(m[1]), atoi(m[2]), atoi(m[3])))
	}
	for _, m := range reNumDate.FindAllStringSubmatch(text, -1) {
		a, b, y := atoi(m[1]), atoi(m[2]), atoi(m[3])
		add(mkDate(y, b, a))
		if a <= 12 && a != b {
			add(mkDate(y, a, b))
		}
	}
	for _, m := range reDayMonth.FindAllStringSubmatch(text, -1) {
		add(mkDate(atoi(m[3]), int(monthNames[strings.ToLower(m[2])]), atoi(m[1])))
	}
	for _, m := range reMonthDay.FindAllStringSubmatch(text, -1) {
		add(mkDate(atoi(m[3]), int(monthNames[strings.ToLower(m[1])]), atoi(m[2])))
	}
	return out
}

// dateClear reports whether d is written in the quote in a form that can only be
// read one way: with a month name, as YYYY-MM-DD, or in numbers where the day is
// over 12 or equals the month. 03/04/2026 is not clear: it may be 3 April or 4 March.
func dateClear(quote string, d time.Time) bool {
	atoi := func(s string) int { n, _ := strconv.Atoi(s); return n }
	for _, m := range reISODate.FindAllStringSubmatch(quote, -1) {
		if t, ok := mkDate(atoi(m[1]), atoi(m[2]), atoi(m[3])); ok && t.Equal(d) {
			return true
		}
	}
	for _, m := range reNumDate.FindAllStringSubmatch(quote, -1) {
		a, b, y := atoi(m[1]), atoi(m[2]), atoi(m[3])
		if a > 12 || b > 12 || a == b {
			if t, ok := mkDate(y, b, a); ok && t.Equal(d) {
				return true
			}
			if t, ok := mkDate(y, a, b); ok && t.Equal(d) {
				return true
			}
		}
	}
	for _, m := range reDayMonth.FindAllStringSubmatch(quote, -1) {
		if t, ok := mkDate(atoi(m[3]), int(monthNames[strings.ToLower(m[2])]), atoi(m[1])); ok && t.Equal(d) {
			return true
		}
	}
	for _, m := range reMonthDay.FindAllStringSubmatch(quote, -1) {
		if t, ok := mkDate(atoi(m[3]), int(monthNames[strings.ToLower(m[1])]), atoi(m[2])); ok && t.Equal(d) {
			return true
		}
	}
	return false
}

func dateWritten(quote string, d time.Time) bool {
	for _, t := range datesIn(quote) {
		if t.Equal(d) {
			return true
		}
	}
	return false
}

// ---- durations ----

var reDuration = regexp.MustCompile(`(?i)^\s*(\d{1,4})\s*(day|days|week|weeks|month|months|year|years)\s*$`)

// Duration is a length of time as written in a contract.
type Duration struct {
	N    int
	Unit string // days | months | years (weeks become days)
}

func (d Duration) String() string {
	unit := d.Unit
	if d.N == 1 {
		unit = strings.TrimSuffix(unit, "s")
	}
	return fmt.Sprintf("%d %s", d.N, unit)
}

// addMonths moves t by n months and keeps the day within the month: 31 Dec
// minus 3 months is 30 Sep, not 1 Oct. A deadline must never move later.
func addMonths(t time.Time, n int) time.Time {
	y, m, day := t.Date()
	first := time.Date(y, m, 1, 0, 0, 0, 0, time.UTC).AddDate(0, n, 0)
	last := first.AddDate(0, 1, -1).Day()
	if day > last {
		day = last
	}
	return time.Date(first.Year(), first.Month(), day, 0, 0, 0, 0, time.UTC)
}

// Before returns t moved back by the duration.
func (d Duration) Before(t time.Time) time.Time {
	switch d.Unit {
	case "months":
		return addMonths(t, -d.N)
	case "years":
		return addMonths(t, -12*d.N)
	}
	return t.AddDate(0, 0, -d.N)
}

// After returns t moved on by the duration.
func (d Duration) After(t time.Time) time.Time {
	switch d.Unit {
	case "months":
		return addMonths(t, d.N)
	case "years":
		return addMonths(t, 12*d.N)
	}
	return t.AddDate(0, 0, d.N)
}

// ParseDurationValue reads "90 days", "24 months", "2 years" or "4 weeks".
func ParseDurationValue(v string) (Duration, bool) {
	m := reDuration.FindStringSubmatch(v)
	if m == nil {
		return Duration{}, false
	}
	n, _ := strconv.Atoi(m[1])
	if n <= 0 {
		return Duration{}, false
	}
	unit := strings.ToLower(m[2])
	switch {
	case strings.HasPrefix(unit, "day"):
		return Duration{n, "days"}, true
	case strings.HasPrefix(unit, "week"):
		return Duration{n * 7, "days"}, true
	case strings.HasPrefix(unit, "month"):
		return Duration{n, "months"}, true
	}
	return Duration{n, "years"}, true
}

var numberWords = map[string]int{
	"one": 1, "two": 2, "three": 3, "four": 4, "five": 5, "six": 6, "seven": 7, "eight": 8, "nine": 9, "ten": 10,
	"eleven": 11, "twelve": 12, "fourteen": 14, "fifteen": 15, "eighteen": 18, "twenty": 20, "twenty-one": 21,
	"twenty-four": 24, "thirty": 30, "thirty-six": 36, "forty-five": 45, "sixty": 60, "ninety": 90,
}

var reWordToken = regexp.MustCompile(`(?i)[a-z]+(?:-[a-z]+)?|\d+`)

// numberWritten reports whether n appears in the quote as digits or as a word.
func numberWritten(quote string, n int) bool {
	for _, tok := range reWordToken.FindAllString(quote, -1) {
		if v, err := strconv.Atoi(tok); err == nil && v == n {
			return true
		}
		if numberWords[strings.ToLower(tok)] == n {
			return true
		}
	}
	return false
}

// ---- amounts ----

var reAmountValue = regexp.MustCompile(`^([A-Z]{3})\s+(\d+(?:\.\d{1,2})?)$`)

// Amount is a sum of money with its currency code.
type Amount struct {
	Currency string
	Value    float64
}

func (a Amount) String() string { return fmt.Sprintf("%s %.2f", a.Currency, a.Value) }

// ParseAmountValue reads "ZMW 1250000.00". The model is asked to give ZMW for
// kwacha (K, ZK, ZMK, kwacha) and the ISO code for other currencies.
func ParseAmountValue(v string) (Amount, bool) {
	v = strings.ToUpper(strings.TrimSpace(strings.ReplaceAll(v, ",", "")))
	m := reAmountValue.FindStringSubmatch(v)
	if m == nil {
		return Amount{}, false
	}
	f, err := strconv.ParseFloat(m[2], 64)
	if err != nil || f < 0 {
		return Amount{}, false
	}
	return Amount{Currency: m[1], Value: f}, true
}

var (
	reNumberInText = regexp.MustCompile(`\d[\d,\s]*(?:\.\d+)?`)
	reScale        = regexp.MustCompile(`(?i)^\s*(million|m|bn|billion|thousand|k)\b`)
)

// amountWritten reports whether the amount appears in the quote, allowing for
// thousands separators and "1.5 million".
func amountWritten(quote string, value float64) bool {
	locs := reNumberInText.FindAllStringIndex(quote, -1)
	for _, loc := range locs {
		raw := strings.TrimSpace(quote[loc[0]:loc[1]])
		clean := strings.NewReplacer(",", "", " ", "").Replace(raw)
		f, err := strconv.ParseFloat(clean, 64)
		if err != nil {
			continue
		}
		if math.Abs(f-value) < 0.005 {
			return true
		}
		if m := reScale.FindStringSubmatch(quote[loc[1]:]); m != nil {
			mult := 1.0
			switch strings.ToLower(m[1]) {
			case "million", "m":
				mult = 1e6
			case "billion", "bn":
				mult = 1e9
			case "thousand", "k":
				mult = 1e3
			}
			if math.Abs(f*mult-value) < 0.5 {
				return true
			}
		}
	}
	return false
}

// ---- renewal ----

// ParseRenewalValue reads AUTO, MANUAL or NONE.
func ParseRenewalValue(v string) (string, bool) {
	switch strings.ToUpper(strings.TrimSpace(v)) {
	case "AUTO", "AUTOMATIC":
		return "AUTO", true
	case "MANUAL":
		return "MANUAL", true
	case "NONE", "NO":
		return "NONE", true
	}
	return "", false
}

// NormalizeValue checks a value typed by a person against the term's kind and returns its normal form.
func NormalizeValue(spec TermSpec, v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return "", fmt.Errorf("a value is required")
	}
	switch spec.Kind {
	case KindDate:
		if t, ok := ParseDateValue(v); ok {
			return t.Format("2006-01-02"), nil
		}
		return "", fmt.Errorf("enter the date as YYYY-MM-DD")
	case KindDuration:
		if d, ok := ParseDurationValue(v); ok {
			return d.String(), nil
		}
		return "", fmt.Errorf("enter a number and days, weeks, months or years, for example 90 days")
	case KindAmount:
		if a, ok := ParseAmountValue(v); ok {
			return a.String(), nil
		}
		if f, err := strconv.ParseFloat(strings.ReplaceAll(v, ",", ""), 64); err == nil && f >= 0 {
			return Amount{"ZMW", f}.String(), nil
		}
		return "", fmt.Errorf("enter the amount, for example ZMW 1250000")
	case KindRenewal:
		if r, ok := ParseRenewalValue(v); ok {
			return r, nil
		}
		return "", fmt.Errorf("choose automatic, manual or none")
	}
	if len([]rune(v)) > 1000 {
		v = string([]rune(v)[:1000])
	}
	return v, nil
}
