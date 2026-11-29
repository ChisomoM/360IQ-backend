package proposals

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// Limits on what a feature may submit.
const (
	MaxEvidence     = 50       // evidence items kept per proposal, also after merging
	MaxContentBytes = 64 << 10 // AI content or reviewer edit, as JSON
	maxSummaryRunes = 500
	maxReasonRunes  = 1000
	maxQuoteRunes   = 2000
	maxFingerprint  = 512

	// DefaultDeniedRetention is used when Service.DeniedRetention is zero.
	DefaultDeniedRetention = 90 * 24 * time.Hour

	// staleAfter is the age after which a dated source counts as old for the
	// confidence warnings.
	staleAfter = 2 * 365 * 24 * time.Hour
)

func invalidf(format string, args ...interface{}) error {
	return fmt.Errorf("%w: "+format, append([]interface{}{ErrInvalid}, args...)...)
}

// ValidateNew checks everything about a new proposal that needs neither the
// database nor the source texts: required fields, the confidence and its
// reason, the evidence shape, the content JSON and the protected-attribute
// filter. It returns an error wrapping ErrInvalid.
func ValidateNew(in NewProposal) error {
	if strings.TrimSpace(in.Type) == "" {
		return invalidf("type is required")
	}
	if strings.TrimSpace(in.Feature) == "" {
		return invalidf("feature is required")
	}
	fp := strings.TrimSpace(in.Fingerprint)
	if fp == "" {
		return invalidf("fingerprint is required")
	}
	if len(fp) > maxFingerprint {
		return invalidf("fingerprint is too long")
	}
	if strings.TrimSpace(in.Summary) == "" {
		return invalidf("summary is required")
	}
	if utf8.RuneCountInString(in.Summary) > maxSummaryRunes {
		return invalidf("summary is too long")
	}
	if math.IsNaN(in.Confidence) || in.Confidence < 0 || in.Confidence > 1 {
		return invalidf("confidence must be between 0 and 1")
	}
	if strings.TrimSpace(in.ConfidenceReason) == "" {
		return invalidf("a confidence reason is required")
	}
	if utf8.RuneCountInString(in.ConfidenceReason) > maxReasonRunes {
		return invalidf("confidence reason is too long")
	}
	if in.SubjectID != nil && strings.TrimSpace(in.SubjectKind) == "" {
		return invalidf("subject kind is required when a subject is given")
	}
	if err := validJSON(in.Content, "content"); err != nil {
		return err
	}
	if len(in.Evidence) == 0 {
		return invalidf("at least one piece of evidence is required")
	}
	if len(in.Evidence) > MaxEvidence {
		return invalidf("at most %d pieces of evidence are allowed", MaxEvidence)
	}
	for i, ev := range in.Evidence {
		if err := validateEvidence(i+1, ev); err != nil {
			return err
		}
	}
	return checkProtected(in.Content, in.Summary, in.ConfidenceReason)
}

func validJSON(raw json.RawMessage, what string) error {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || bytes.Equal(t, []byte("null")) {
		return invalidf("%s is required", what)
	}
	if len(t) > MaxContentBytes {
		return invalidf("%s is too large", what)
	}
	if !json.Valid(t) {
		return invalidf("%s is not valid JSON", what)
	}
	return nil
}

// isEmptyJSON reports whether raw carries no value (absent, blank or null).
func isEmptyJSON(raw json.RawMessage) bool {
	t := bytes.TrimSpace(raw)
	return len(t) == 0 || bytes.Equal(t, []byte("null"))
}

func compactJSON(raw json.RawMessage) string {
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return string(bytes.TrimSpace(raw))
	}
	return buf.String()
}

func validateEvidence(n int, ev Evidence) error {
	switch ev.Kind {
	case EvidenceWeb:
		if strings.TrimSpace(ev.URL) == "" {
			return invalidf("evidence %d: a web source needs a URL", n)
		}
	case EvidenceDocument:
		if ev.DocumentID == nil || *ev.DocumentID == uuid.Nil {
			return invalidf("evidence %d: a document source needs a document id", n)
		}
	case EvidenceProfile:
		if strings.TrimSpace(ev.Field) == "" {
			return invalidf("evidence %d: a profile source needs a field", n)
		}
	default:
		return invalidf("evidence %d: unknown kind %q", n, ev.Kind)
	}
	if utf8.RuneCountInString(ev.Quote) > maxQuoteRunes {
		return invalidf("evidence %d: the quote is too long", n)
	}
	return nil
}

// Protected-attribute filter.
//
// This is a backstop, not a classifier. It rejects a proposal whose content,
// summary or confidence reason uses words that point at race, ethnicity,
// tribe, religion, gender, age, health or political opinion, so that an agent
// cannot base a claim on them. Matching is case-insensitive and on word
// boundaries. The lists are kept small on purpose:
//   - age matches only stated ages ("aged 54", "age: 54", "54 years old") and
//     birth dates, never the bare word, so "the age of the contract" passes,
//     and "page age 3 days" (the age of a source) is ignored;
//   - health matches phrases such as "health condition" or "medical history"
//     and a few clear words (disability, diagnosis, pregnant, HIV), so company
//     names such as "Lusaka Health Ltd" pass;
//   - political matches political party, affiliation, views or beliefs, so
//     "politically exposed person" (PEP screening) passes;
//   - race also matches the sense of a contest ("a race for the tender"); that
//     false positive is accepted.
//
// JSON object keys are checked as well as string values, so a content field
// named "gender" or "date_of_birth" is rejected. Evidence quotes are not
// checked: they are source text, not the agent's claim.
var protectedRules = []struct {
	category string
	re       *regexp.Regexp
	ignore   *regexp.Regexp // removed from the text before re runs
}{
	{"race", regexp.MustCompile(`(?i)\brac(e|es|ial|ially)\b`), nil},
	{"ethnicity", regexp.MustCompile(`(?i)\bethnic(ity|ities|ally)?\b`), nil},
	{"tribe", regexp.MustCompile(`(?i)\btrib(e|es|al|alism)\b`), nil},
	{"religion", regexp.MustCompile(`(?i)\breligio(n|ns|us)\b`), nil},
	{"gender", regexp.MustCompile(`(?i)\b(gender|sex)\b`), nil},
	{"age", regexp.MustCompile(`(?i)\bage[ds]?\s*:?\s*\d{1,3}\b|\b\d{1,3}[\s-]*(years?|yrs?)[\s-]*old\b|\bdate[\s_-]*of[\s_-]*birth\b|\bbirth[\s_-]*date\b|\bdob\b`),
		regexp.MustCompile(`(?i)\b(page|source|article|content|data)[\s_-]+age\b`)},
	{"health", regexp.MustCompile(`(?i)\b(health|medical)[\s_-]+(condition|conditions|status|history|record|records|issue|issues|problem|problems)\b|\bdisab(led|ility|ilities)\b|\bdiagnos(is|ed|es)\b|\bpregnan(t|cy)\b|\bhiv\b`), nil},
	{"political", regexp.MustCompile(`(?i)\bpolitical[\s_-]+(party|parties|affiliation|affiliations|view|views|opinion|opinions|leaning|leanings|belief|beliefs|membership)\b|\bparty[\s_-]+(affiliation|membership)\b`), nil},
}

// protectedKeys are JSON keys that name a protected attribute on their own.
var protectedKeys = map[string]string{
	"age": "age", "health": "health", "medical": "health",
}

// ProtectedAttributes returns the protected-attribute categories found in the
// texts, sorted and without repeats.
func ProtectedAttributes(texts ...string) []string {
	seen := map[string]bool{}
	for _, t := range texts {
		for _, r := range protectedRules {
			s := t
			if r.ignore != nil {
				s = r.ignore.ReplaceAllString(s, " ")
			}
			if !seen[r.category] && r.re.MatchString(s) {
				seen[r.category] = true
			}
		}
	}
	out := make([]string, 0, len(seen))
	for c := range seen {
		out = append(out, c)
	}
	sort.Strings(out)
	return out
}

// checkProtected runs the filter over JSON content (keys and string values)
// and the given plain texts.
func checkProtected(content json.RawMessage, texts ...string) error {
	values, keys := jsonTexts(content)
	all := append(append([]string{}, texts...), values...)
	all = append(all, keys...)
	hits := ProtectedAttributes(all...)
	for _, k := range keys {
		if c, ok := protectedKeys[strings.ToLower(strings.TrimSpace(k))]; ok {
			hits = append(hits, c)
		}
	}
	hits = uniqueSorted(hits)
	if len(hits) > 0 {
		return invalidf("the proposal refers to a protected attribute (%s)", strings.Join(hits, ", "))
	}
	return nil
}

// jsonTexts returns the string values and object keys in a JSON document. If
// raw is not JSON it is returned as one value.
func jsonTexts(raw json.RawMessage) (values, keys []string) {
	if isEmptyJSON(raw) {
		return nil, nil
	}
	var v interface{}
	if err := json.Unmarshal(raw, &v); err != nil {
		return []string{string(raw)}, nil
	}
	var walk func(interface{})
	walk = func(x interface{}) {
		switch t := x.(type) {
		case string:
			values = append(values, t)
		case []interface{}:
			for _, e := range t {
				walk(e)
			}
		case map[string]interface{}:
			for k, e := range t {
				keys = append(keys, strings.NewReplacer("_", " ", "-", " ").Replace(k))
				walk(e)
			}
		}
	}
	walk(v)
	return values, keys
}

func uniqueSorted(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, s := range in {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}

// Quote matching.

var matchReplacer = strings.NewReplacer(
	"‘", "'", "’", "'", "‚", "'", "‛", "'",
	"“", `"`, "”", `"`, "„", `"`,
	"‐", "-", "‑", "-", "‒", "-", "–", "-", "—", "-", "−", "-",
	"…", "...",
)

// normalizeForMatch lowercases, unifies typographic quotes and dashes, and
// collapses every run of whitespace to one space.
func normalizeForMatch(s string) string {
	return strings.Join(strings.Fields(matchReplacer.Replace(strings.ToLower(s))), " ")
}

// QuoteFound reports whether quote appears in text, ignoring case, whitespace
// differences and typographic quotes and dashes. Surrounding quote marks are
// ignored, and an ellipsis ("...") inside the quote splits it into parts that
// must appear in order.
func QuoteFound(text, quote string) bool {
	t := normalizeForMatch(text)
	q := strings.Trim(normalizeForMatch(quote), ` "'`)
	parts := []string{}
	for _, p := range strings.Split(q, "...") {
		if p = strings.Trim(p, ` "'`); p != "" {
			parts = append(parts, p)
		}
	}
	if len(parts) == 0 {
		return false
	}
	at := 0
	for _, p := range parts {
		i := strings.Index(t[at:], p)
		if i < 0 {
			return false
		}
		at += i + len(p)
	}
	return true
}

// Confidence warnings. Code flags; it never changes the AI's confidence.
const (
	WarnHighSingleSource = "Confidence is high but rests on a single source."
	WarnHighNoQuote      = "Confidence is high but no source has a quote."
	WarnHighStale        = "Confidence is high but every dated source is more than two years old."
	WarnLowManySources   = "Confidence is low although three or more quoted sources back the claim."
)

func isConfidenceWarning(w string) bool {
	switch w {
	case WarnHighSingleSource, WarnHighNoQuote, WarnHighStale, WarnLowManySources:
		return true
	}
	return false
}

// UncheckedQuoteWarning is the warning added when a quote's source text is not
// stored, so code could not check it.
func UncheckedQuoteWarning(ev Evidence) string {
	return fmt.Sprintf("The quote from %s could not be checked against stored text.", sourceLabel(ev))
}

func sourceLabel(ev Evidence) string {
	switch {
	case strings.TrimSpace(ev.Title) != "":
		return strings.TrimSpace(ev.Title)
	case strings.TrimSpace(ev.URL) != "":
		return strings.TrimSpace(ev.URL)
	case ev.DocumentID != nil:
		if ev.Page > 0 {
			return fmt.Sprintf("document %s page %d", ev.DocumentID, ev.Page)
		}
		return "document " + ev.DocumentID.String()
	case ev.Field != "":
		return "profile field " + ev.Field
	}
	return "a source"
}

// sourceKey identifies the source behind a piece of evidence (not the quote),
// to count distinct sources.
func sourceKey(ev Evidence) string {
	switch ev.Kind {
	case EvidenceWeb:
		return "web|" + strings.TrimRight(strings.ToLower(strings.TrimSpace(ev.URL)), "/")
	case EvidenceDocument:
		id := ""
		if ev.DocumentID != nil {
			id = ev.DocumentID.String()
		}
		return fmt.Sprintf("doc|%s|%d", id, ev.Version)
	default:
		return "profile|" + strings.ToLower(strings.TrimSpace(ev.Field))
	}
}

// evidenceKey identifies one piece of evidence, to merge duplicates.
func evidenceKey(ev Evidence) string {
	return fmt.Sprintf("%s|%d|%s", sourceKey(ev), ev.Page, normalizeForMatch(ev.Quote))
}

// ConfidenceWarnings returns warnings for a confidence that looks out of line
// with its evidence:
//   - HIGH band backed by one distinct source;
//   - HIGH band where no evidence carries a quote;
//   - HIGH band where every dated source (PublishedAt) is over two years old;
//   - LOW band although three or more distinct sources carry quotes.
func ConfidenceWarnings(confidence float64, evidence []Evidence, now time.Time) []string {
	sources := map[string]bool{}
	quoted := map[string]bool{}
	dated, stale := 0, 0
	for _, ev := range evidence {
		k := sourceKey(ev)
		sources[k] = true
		if strings.TrimSpace(ev.Quote) != "" {
			quoted[k] = true
		}
		if ev.PublishedAt != nil {
			dated++
			if now.Sub(*ev.PublishedAt) > staleAfter {
				stale++
			}
		}
	}
	var out []string
	switch Band(confidence) {
	case BandHigh:
		if len(sources) < 2 {
			out = append(out, WarnHighSingleSource)
		}
		if len(quoted) == 0 {
			out = append(out, WarnHighNoQuote)
		}
		if dated > 0 && stale == dated {
			out = append(out, WarnHighStale)
		}
	case BandLow:
		if len(quoted) >= 3 {
			out = append(out, WarnLowManySources)
		}
	}
	return out
}

// mergeEvidence appends the new evidence that is not already present, up to
// MaxEvidence items.
func mergeEvidence(old, add []Evidence) []Evidence {
	seen := map[string]bool{}
	out := make([]Evidence, 0, len(old)+len(add))
	for _, list := range [][]Evidence{old, add} {
		for _, ev := range list {
			k := evidenceKey(ev)
			if seen[k] || len(out) >= MaxEvidence {
				continue
			}
			seen[k] = true
			out = append(out, ev)
		}
	}
	return out
}

// mergeWarnings keeps the old non-confidence warnings, adds the new quote
// warnings and recomputes the confidence warnings for the merged evidence.
func mergeWarnings(old, quoteWarnings []string, confidence float64, evidence []Evidence, now time.Time) []string {
	keep := []string{}
	for _, w := range old {
		if !isConfidenceWarning(w) {
			keep = append(keep, w)
		}
	}
	keep = append(keep, quoteWarnings...)
	keep = append(keep, ConfidenceWarnings(confidence, evidence, now)...)
	seen := map[string]bool{}
	out := []string{}
	for _, w := range keep {
		if !seen[w] {
			seen[w] = true
			out = append(out, w)
		}
	}
	return out
}
