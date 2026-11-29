package proposals

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

func goodProposal() NewProposal {
	return NewProposal{
		Type:             "test.role",
		Feature:          "research.company",
		Fingerprint:      "acc-1|cfo|chipo banda",
		Summary:          "Chipo Banda is the CFO",
		Content:          json.RawMessage(`{"name":"Chipo Banda","role":"CFO"}`),
		Confidence:       0.6,
		ConfidenceReason: "Named on the company leadership page",
		Evidence: []Evidence{
			{Kind: EvidenceWeb, URL: "https://example.com/team", Quote: "Chipo Banda, Chief Financial Officer"},
		},
	}
}

func TestValidateNew(t *testing.T) {
	if err := ValidateNew(goodProposal()); err != nil {
		t.Fatalf("a good proposal: %v", err)
	}
	docID := uuid.New()
	cases := map[string]func(*NewProposal){
		"negative confidence":  func(p *NewProposal) { p.Confidence = -0.1 },
		"confidence above one": func(p *NewProposal) { p.Confidence = 1.1 },
		"NaN confidence":       func(p *NewProposal) { p.Confidence = math.NaN() },
		"empty reason":         func(p *NewProposal) { p.ConfidenceReason = "  " },
		"no evidence":          func(p *NewProposal) { p.Evidence = nil },
		"no type":              func(p *NewProposal) { p.Type = "" },
		"no fingerprint":       func(p *NewProposal) { p.Fingerprint = "" },
		"no summary":           func(p *NewProposal) { p.Summary = "" },
		"bad content":          func(p *NewProposal) { p.Content = json.RawMessage(`{"a":`) },
		"null content":         func(p *NewProposal) { p.Content = json.RawMessage(`null`) },
		"web without url":      func(p *NewProposal) { p.Evidence = []Evidence{{Kind: EvidenceWeb}} },
		"document without id":  func(p *NewProposal) { p.Evidence = []Evidence{{Kind: EvidenceDocument}} },
		"profile without field": func(p *NewProposal) {
			p.Evidence = []Evidence{{Kind: EvidenceProfile}}
		},
		"unknown kind":         func(p *NewProposal) { p.Evidence = []Evidence{{Kind: "RUMOUR"}} },
		"subject without kind": func(p *NewProposal) { id := uuid.New(); p.SubjectID = &id },
		"stated age in content": func(p *NewProposal) {
			p.Content = json.RawMessage(`{"note":"She is aged 54"}`)
		},
		"religion in reason": func(p *NewProposal) { p.ConfidenceReason = "Matches his religious community" },
		"tribe in summary":   func(p *NewProposal) { p.Summary = "Same tribe as the founder" },
		"gender key":         func(p *NewProposal) { p.Content = json.RawMessage(`{"gender":"F"}`) },
		"age key":            func(p *NewProposal) { p.Content = json.RawMessage(`{"age":54}`) },
		"date of birth key":  func(p *NewProposal) { p.Content = json.RawMessage(`{"date_of_birth":"1970-01-01"}`) },
		"health phrase":      func(p *NewProposal) { p.ConfidenceReason = "Mentions a health condition" },
		"political party":    func(p *NewProposal) { p.Content = json.RawMessage(`{"note":"political party member"}`) },
		"ethnicity":          func(p *NewProposal) { p.Summary = "Ethnic background noted" },
	}
	for name, mutate := range cases {
		p := goodProposal()
		mutate(&p)
		if err := ValidateNew(p); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: want ErrInvalid, got %v", name, err)
		}
	}
	allowed := map[string]func(*NewProposal){
		"document evidence":        func(p *NewProposal) { p.Evidence = []Evidence{{Kind: EvidenceDocument, DocumentID: &docID, Page: 2}} },
		"PEP wording":              func(p *NewProposal) { p.Summary = "Possible politically exposed person" },
		"page age in reason":       func(p *NewProposal) { p.ConfidenceReason = "Recent source, page age 3 days" },
		"health company name":      func(p *NewProposal) { p.Content = json.RawMessage(`{"employer":"Lusaka Health Ltd"}`) },
		"age of contract":          func(p *NewProposal) { p.ConfidenceReason = "Given the age of the contract" },
		"words containing a term":  func(p *NewProposal) { p.Summary = "Tracer in Sussex, embraced the agenda" },
		"confidence at the bounds": func(p *NewProposal) { p.Confidence = 1 },
	}
	for name, mutate := range allowed {
		p := goodProposal()
		mutate(&p)
		if err := ValidateNew(p); err != nil {
			t.Errorf("%s: want valid, got %v", name, err)
		}
	}
}

func TestProtectedAttributes(t *testing.T) {
	got := ProtectedAttributes("racial profile", "a 45-year-old man", "HIV status")
	want := []string{"age", "health", "race"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("got %v want %v", got, want)
	}
	if got := ProtectedAttributes("Chief Financial Officer since 2019"); len(got) != 0 {
		t.Errorf("plain text flagged: %v", got)
	}
}

func TestQuoteFound(t *testing.T) {
	text := "Our team:\n  Chipo   Banda, Chief Financial Officer.\nShe joined in 2019 — after years at ZCCM."
	for _, q := range []string{
		"chipo banda, chief financial officer",
		"“Chipo Banda, Chief Financial Officer”",
		"Chipo Banda ... joined in 2019",
		"joined in 2019 - after years",
	} {
		if !QuoteFound(text, q) {
			t.Errorf("should be found: %q", q)
		}
	}
	for _, q := range []string{"Chipo Banda, Chief Executive Officer", "joined in 2019 ... Chipo Banda", "", "..."} {
		if QuoteFound(text, q) {
			t.Errorf("should not be found: %q", q)
		}
	}
}

func TestConfidenceWarnings(t *testing.T) {
	now := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	old := now.AddDate(-3, 0, 0)
	single := []Evidence{{Kind: EvidenceWeb, URL: "https://a.example"}}
	got := ConfidenceWarnings(0.9, single, now)
	if len(got) != 2 || got[0] != WarnHighSingleSource || got[1] != WarnHighNoQuote {
		t.Errorf("high, single unquoted source: %v", got)
	}
	two := []Evidence{
		{Kind: EvidenceWeb, URL: "https://a.example", Quote: "x"},
		{Kind: EvidenceWeb, URL: "https://b.example/", Quote: "y"},
	}
	if got := ConfidenceWarnings(0.9, two, now); len(got) != 0 {
		t.Errorf("high with two quoted sources: %v", got)
	}
	// the same URL twice is one source
	same := []Evidence{{Kind: EvidenceWeb, URL: "https://a.example", Quote: "x"}, {Kind: EvidenceWeb, URL: "https://A.example/", Quote: "y"}}
	if got := ConfidenceWarnings(0.9, same, now); len(got) != 1 || got[0] != WarnHighSingleSource {
		t.Errorf("one source twice: %v", got)
	}
	stale := []Evidence{
		{Kind: EvidenceWeb, URL: "https://a.example", Quote: "x", PublishedAt: &old},
		{Kind: EvidenceWeb, URL: "https://b.example", Quote: "y", PublishedAt: &old},
	}
	if got := ConfidenceWarnings(0.8, stale, now); len(got) != 1 || got[0] != WarnHighStale {
		t.Errorf("stale: %v", got)
	}
	many := append(two, Evidence{Kind: EvidenceWeb, URL: "https://c.example", Quote: "z"})
	if got := ConfidenceWarnings(0.2, many, now); len(got) != 1 || got[0] != WarnLowManySources {
		t.Errorf("low with many: %v", got)
	}
	if got := ConfidenceWarnings(0.5, single, now); len(got) != 0 {
		t.Errorf("medium: %v", got)
	}
}

func TestMergeEvidenceAndWarnings(t *testing.T) {
	a := Evidence{Kind: EvidenceWeb, URL: "https://a.example", Quote: "x"}
	b := Evidence{Kind: EvidenceWeb, URL: "https://b.example", Quote: "y"}
	got := mergeEvidence([]Evidence{a}, []Evidence{a, b})
	if len(got) != 2 {
		t.Fatalf("merge: %v", got)
	}
	now := time.Now()
	w := mergeWarnings([]string{WarnHighSingleSource, "kept"}, []string{"new"}, 0.9, got, now)
	if strings.Join(w, "|") != "kept|new" {
		t.Errorf("warnings recomputed for merged evidence: %v", w)
	}
}

func TestStepText(t *testing.T) {
	got := stepText(`{"results":[{"title":"Team","text":"Chipo Banda, CFO"}],"n":1}`, "")
	if !strings.Contains(got, "Chipo Banda, CFO") || !strings.Contains(got, "Team") {
		t.Errorf("json: %q", got)
	}
	if stepText("plain page text", "https://a.example") != "plain page text" {
		t.Error("non-JSON response is used as is")
	}

	// only the cited page's text counts
	two := `[{"url":"https://a.example/team/","text":"Alpha fact"},{"url":"https://b.example","text":"Beta fact"}]`
	got = stepText(two, "https://A.example/team#top")
	if !strings.Contains(got, "Alpha fact") || strings.Contains(got, "Beta fact") {
		t.Errorf("cited page only: %q", got)
	}
	if got := stepText(two, "https://c.example"); got != "" {
		t.Errorf("a page the step does not hold is unavailable: %q", got)
	}
	// a fetched page: the body is the plain-text source
	fetch := `{"type":"web_fetch_tool_result","content":{"type":"web_fetch_result","url":"https://a.example","content":{"type":"document","title":"A","source":{"type":"text","media_type":"text/plain","data":"Fetched body"}}}}`
	if got := stepText(fetch, "https://a.example"); !strings.Contains(got, "Fetched body") {
		t.Errorf("fetch: %q", got)
	}
	// a search result has no readable body, so its quotes cannot be checked
	search := `{"type":"web_search_tool_result","content":[{"type":"web_search_result","url":"https://a.example","title":"A","encrypted_content":"xyz"}]}`
	if got := stepText(search, "https://a.example"); got != "" {
		t.Errorf("search result: %q", got)
	}
}

type fakeSource struct {
	text string
	ok   bool
	err  error
	kind string
}

func (f fakeSource) Text(_ context.Context, _ *gorm.DB, _ string, ev Evidence) (string, bool, error) {
	if f.kind != "" && ev.Kind != f.kind {
		return "", false, nil
	}
	return f.text, f.ok, f.err
}

func TestCheckQuotes(t *testing.T) {
	ctx := context.Background()
	ev := []Evidence{{Kind: EvidenceWeb, URL: "https://a.example", Title: "Team page", Quote: "Chipo Banda, CFO"}}

	s := &Service{Sources: []SourceText{fakeSource{text: "Our CFO is Chipo Banda, CFO since 2019", ok: true}}}
	if w, err := s.checkQuotes(ctx, nil, "t", ev); err != nil || len(w) != 0 {
		t.Errorf("found: %v %v", w, err)
	}
	s = &Service{Sources: []SourceText{fakeSource{text: "nothing relevant", ok: true}}}
	if _, err := s.checkQuotes(ctx, nil, "t", ev); !errors.Is(err, ErrInvalid) {
		t.Errorf("text available and quote missing must reject: %v", err)
	}
	s = &Service{}
	w, err := s.checkQuotes(ctx, nil, "t", ev)
	if err != nil || len(w) != 1 || !strings.Contains(w[0], "Team page") {
		t.Errorf("no source: %v %v", w, err)
	}
	boom := errors.New("db down")
	s = &Service{Sources: []SourceText{fakeSource{err: boom}}}
	if _, err := s.checkQuotes(ctx, nil, "t", ev); !errors.Is(err, boom) {
		t.Errorf("source error: %v", err)
	}
	// by kind: only the DOCUMENT source answers, so a WEB quote is unchecked
	s = &Service{Sources: []SourceText{SourcesByKind{EvidenceDocument: fakeSource{text: "x", ok: true}}}}
	if w, err := s.checkQuotes(ctx, nil, "t", ev); err != nil || len(w) != 1 {
		t.Errorf("by kind: %v %v", w, err)
	}
	// StepSource ignores evidence without a step, before touching the database
	if _, ok, err := (StepSource{}).Text(ctx, nil, "t", ev[0]); ok || err != nil {
		t.Errorf("step source without a step: %v %v", ok, err)
	}
}

func TestBand(t *testing.T) {
	if Band(0.75) != BandHigh || Band(0.4) != BandMedium || Band(0.39) != BandLow {
		t.Error("bands")
	}
}
