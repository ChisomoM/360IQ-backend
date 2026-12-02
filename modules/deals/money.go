package deals

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"backend/models"
)

// Currencies a deal can be in. ZMW is the default and the base currency.
var Currencies = []string{"ZMW", "USD", "GBP", "EUR", "CNY"}

// DefaultCurrency is the currency of a new deal and the base currency of an organisation.
const DefaultCurrency = "ZMW"

// maxMajor caps an amount at ten trillion, far above any deal and far below
// what fits in minor units in an int64 or exactly in a JavaScript number.
const maxMajor = 1e13

// MaskedAmount is shown in place of a value the viewer may not see.
const MaskedAmount = models.MaskedAmount

// ValidCurrency reports whether code is one of Currencies.
func ValidCurrency(code string) bool {
	for _, c := range Currencies {
		if c == code {
			return true
		}
	}
	return false
}

// NormalizeCurrency upper-cases and checks a currency code; "" gives the default.
func NormalizeCurrency(code string) (string, error) {
	code = strings.ToUpper(strings.TrimSpace(code))
	if code == "" {
		return DefaultCurrency, nil
	}
	if !ValidCurrency(code) {
		return "", invalid("choose one of %s", strings.Join(Currencies, ", "))
	}
	return code, nil
}

// ToMinor turns an amount in major units into minor units. It refuses negative
// amounts, more than two decimals and amounts above maxMajor.
func ToMinor(major float64) (int64, error) {
	if math.IsNaN(major) || math.IsInf(major, 0) || major < 0 {
		return 0, invalid("the value must be zero or more")
	}
	if major > maxMajor {
		return 0, invalid("the value is too large")
	}
	// the shortest form of the number as it was sent says how many decimals it has
	if s := strconv.FormatFloat(major, 'f', -1, 64); strings.Contains(s, ".") && len(s)-strings.Index(s, ".")-1 > 2 {
		return 0, invalid("the value can have at most two decimals")
	}
	return int64(math.Round(major * 100)), nil
}

// MajorOf returns minor units as major units.
func MajorOf(minor int64) float64 { return float64(minor) / 100 }

// groupThousands writes digits with commas: 1200000 -> 1,200,000.
func groupThousands(n int64) string {
	s := strconv.FormatInt(n, 10)
	if len(s) <= 3 {
		return s
	}
	var b strings.Builder
	pre := len(s) % 3
	if pre > 0 {
		b.WriteString(s[:pre])
	}
	for i := pre; i < len(s); i += 3 {
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

// FormatMinor shows an amount with its currency code first: "ZMW 1,200,000",
// "USD 40,000.50". Cents are shown only when there are any.
func FormatMinor(currency string, minor int64) string {
	neg := minor < 0
	if neg {
		minor = -minor
	}
	s := currency + " "
	if neg {
		s += "-"
	}
	s += groupThousands(minor / 100)
	if c := minor % 100; c != 0 {
		s += fmt.Sprintf(".%02d", c)
	}
	return s
}

// FormatMajor is FormatMinor for an amount in major units, rounded to the cent.
func FormatMajor(currency string, major float64) string {
	return FormatMinor(currency, int64(math.Round(major*100)))
}

// SignalValue is the value written to lead_signals: code, space, two decimals.
func SignalValue(currency string, minor int64) string {
	return fmt.Sprintf("%s %d.%02d", currency, minor/100, minor%100)
}

// RateEntry is one hand-entered rate.
type RateEntry struct {
	Day  time.Time
	Rate float64
}

// RateBook holds every rate of a tenant, newest first per currency, so an amount
// can be converted at the rate in effect on any day.
type RateBook struct {
	Base  string
	byCur map[string][]RateEntry
}

// NewRateBook builds a book; entries need not be sorted.
func NewRateBook(base string, entries map[string][]RateEntry) RateBook {
	b := RateBook{Base: base, byCur: map[string][]RateEntry{}}
	for cur, list := range entries {
		l := append([]RateEntry(nil), list...)
		sort.SliceStable(l, func(i, j int) bool { return l[i].Day.After(l[j].Day) })
		b.byCur[cur] = l
	}
	return b
}

// On returns the rate of currency in effect on day: the newest one with a date
// on or before it. The base currency is always 1.
func (b RateBook) On(currency string, day time.Time) (float64, time.Time, bool) {
	if currency == b.Base {
		return 1, day, true
	}
	for _, e := range b.byCur[currency] {
		if !e.Day.After(day) && e.Rate > 0 {
			return e.Rate, e.Day, true
		}
	}
	return 0, time.Time{}, false
}

// Convert returns the amount in the base currency at the rate in effect on day,
// and false when there is no rate.
func (b RateBook) Convert(currency string, minor int64, day time.Time) (float64, bool) {
	rate, _, ok := b.On(currency, day)
	if !ok {
		return 0, false
	}
	return MajorOf(minor) * rate, true
}

// StaleAfterDays is how old the newest rate of a currency may be before it is stale.
const StaleAfterDays = 30

// Stale lists the currencies, among used, with no rate in effect on today or
// whose rate in effect is more than StaleAfterDays old.
func (b RateBook) Stale(used []string, today time.Time) []string {
	out := []string{}
	for _, c := range Currencies {
		if c == b.Base || !containsStr(used, c) {
			continue
		}
		_, since, ok := b.On(c, today)
		if !ok || today.Sub(since) > StaleAfterDays*24*time.Hour {
			out = append(out, c)
		}
	}
	return out
}

func containsStr(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
