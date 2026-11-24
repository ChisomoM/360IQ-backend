package profiles_test

import (
	"strings"
	"testing"

	"backend/modules/profiles"
)

func TestNormalizePhoneZambia(t *testing.T) {
	cases := map[string]string{
		"0977123456":       "+260977123456",
		"260977123456":     "+260977123456",
		"+260 977 123 456": "+260977123456",
		"+260-977-123-456": "+260977123456",
		"(0977) 123 456":   "+260977123456",
		"977123456":        "+260977123456",
		"00260977123456":   "+260977123456",
		"0211 123456":      "+260211123456",
		"+44 20 7946 0958": "+442079460958",
		"123":              "",
		"":                 "",
		"not a phone":      "",
	}
	for in, want := range cases {
		if got := profiles.NormalizePhone(in); got != want {
			t.Errorf("NormalizePhone(%q) = %q, want %q", in, got, want)
		}
	}
	a, b, c := profiles.NormalizePhone("0977123456"), profiles.NormalizePhone("260977123456"), profiles.NormalizePhone("+260 977 123 456")
	if a != b || b != c {
		t.Fatalf("the three Zambian spellings must normalise equal: %q %q %q", a, b, c)
	}
}

func TestNormalizeEmail(t *testing.T) {
	cases := map[string]string{
		" Bwalya.Mwansa@Mukuba.Example.COM ": "bwalya.mwansa@mukuba.example.com",
		"mailto:a@b.co":                      "a@b.co",
		"not-an-email":                       "",
		"":                                   "",
		"a@":                                 "",
	}
	for in, want := range cases {
		if got := profiles.NormalizeEmail(in); got != want {
			t.Errorf("NormalizeEmail(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNormalizeCompanyName(t *testing.T) {
	same := []string{"Mukuba Copper Ltd", "Mukuba Copper Limited", "MUKUBA COPPER LTD.", "mukuba  copper", "The Mukuba Copper Plc", "Mukuba Copper, Inc."}
	want := profiles.NormalizeCompanyName(same[0])
	if want != "mukuba copper" {
		t.Fatalf("got %q", want)
	}
	for _, s := range same {
		if got := profiles.NormalizeCompanyName(s); got != want {
			t.Errorf("NormalizeCompanyName(%q) = %q, want %q", s, got, want)
		}
	}
	if got := profiles.NormalizeCompanyName("Ltd"); got != "ltd" {
		t.Errorf("a name that is only a suffix must be kept, got %q", got)
	}
	if got := profiles.NormalizeCompanyName("Smith & Sons Co."); got != "smith and sons" {
		t.Errorf("got %q", got)
	}
}

func TestNormalizePersonNameOrderAndTitles(t *testing.T) {
	a := profiles.NormalizePersonName("Bwalya", "Mwansa")
	b := profiles.NormalizePersonName("Mwansa,", "Bwalya")
	c := profiles.NormalizePersonName("Dr. Bwalya", "Mwansa")
	if a != b || a != c {
		t.Fatalf("expected equal, got %q %q %q", a, b, c)
	}
}

func TestDomainsAndFreeMail(t *testing.T) {
	cases := map[string]string{
		"https://www.Mukuba-Copper.example.com/about": "mukuba-copper.example.com",
		"mukuba.example.com":                          "mukuba.example.com",
		"bwalya@mukuba.example.com":                   "mukuba.example.com",
		"http://mukuba.example.com:8080/x":            "mukuba.example.com",
		"localhost":                                   "",
		"":                                            "",
	}
	for in, want := range cases {
		if got := profiles.NormalizeDomain(in); got != want {
			t.Errorf("NormalizeDomain(%q) = %q, want %q", in, got, want)
		}
	}
	for _, free := range []string{"gmail.com", "Yahoo.com", "outlook.com", "hotmail.com", "icloud.com"} {
		if !profiles.IsFreeMailDomain(free) {
			t.Errorf("%s should be free mail", free)
		}
	}
	if profiles.CompanyDomain("someone@gmail.com") != "" {
		t.Error("a gmail address must not give a company domain")
	}
	if profiles.CompanyDomain("someone@mukuba.example.com") != "mukuba.example.com" {
		t.Error("a corporate address gives its domain")
	}
}

func TestNameSimilarityAndCompatibility(t *testing.T) {
	if s := profiles.NameSimilarity("bwalya mwansa", "bwalya mwansa"); s != 1 {
		t.Fatalf("identical = %v", s)
	}
	if s := profiles.NameSimilarity("bwalya mwansa", "bwalia mwansa"); s < 0.85 {
		t.Fatalf("typo should stay similar, got %v", s)
	}
	if s := profiles.NameSimilarity("bwalya mwansa", "chanda phiri"); s > 0.5 {
		t.Fatalf("different names should score low, got %v", s)
	}
	if !profiles.NamesCompatible("bwalya mwansa", "b mwansa") {
		t.Error("initial should be compatible")
	}
	if !profiles.NamesCompatible("bwalya", "bwalya mwansa") {
		t.Error("subset should be compatible")
	}
	if profiles.NamesCompatible("bwalya mwansa", "chanda phiri") {
		t.Error("clearly different names must not be compatible")
	}
	if profiles.NamesCompatible("bwalya mwansa", "bwalya mulenga") {
		t.Error("same first name, different surname is not compatible enough to be strong")
	}
}

func TestPrecedenceRules(t *testing.T) {
	confirmed := profiles.CurrentState{HasValue: true, Status: profiles.StatusConfirmed, Confidence: 1}
	ai := func(c float64) profiles.CurrentState {
		return profiles.CurrentState{HasValue: true, Status: profiles.StatusAISuggested, Confidence: c}
	}
	aiIn := func(c float64) profiles.Incoming {
		return profiles.Incoming{Status: profiles.StatusAISuggested, Confidence: c}
	}
	conf := profiles.Incoming{Status: profiles.StatusConfirmed, Confidence: 1}

	if profiles.ShouldApply(confirmed, aiIn(0.99)) {
		t.Error("an AI suggestion must never replace a confirmed value")
	}
	if !profiles.ShouldApply(confirmed, conf) {
		t.Error("a confirmed value replaces a confirmed value")
	}
	if !profiles.ShouldApply(ai(0.99), conf) {
		t.Error("a confirmed value beats any AI suggestion")
	}
	if !profiles.ShouldApply(profiles.CurrentState{}, aiIn(0.2)) {
		t.Error("an AI suggestion fills an empty field")
	}
	if !profiles.ShouldApply(ai(0.5), aiIn(0.8)) {
		t.Error("a stronger suggestion replaces a weaker one")
	}
	if profiles.ShouldApply(ai(0.8), aiIn(0.5)) {
		t.Error("a weaker suggestion must not replace a stronger one")
	}
	if profiles.ClampConfidence(7) != 1 || profiles.ClampConfidence(-1) != 0 {
		t.Error("confidence is clamped to 0..1")
	}
}

func TestMasking(t *testing.T) {
	email := profiles.MaskEmail("bwalya.mwansa@mukuba.example.com")
	phone := profiles.MaskPhone("+260977123456")
	text := profiles.MaskText("Wants a single supplier")
	for _, m := range []string{email, phone, text} {
		if !profiles.ContainsMask(m) {
			t.Errorf("%q should contain the mask marker", m)
		}
	}
	if strings.Contains(email, "bwalya") || strings.Contains(email, "mukuba") {
		t.Errorf("email leaks: %q", email)
	}
	if strings.Contains(phone, "977123") {
		t.Errorf("phone leaks: %q", phone)
	}
	if strings.Contains(text, "supplier") {
		t.Errorf("text leaks: %q", text)
	}
	if profiles.MaskEmail("") != "" || profiles.MaskPhone("") != "" || profiles.MaskText("  ") != "" {
		t.Error("empty values stay empty so the UI can show them as not provided")
	}
	if profiles.MaskIf(false, "email", "a@b.co") != "a@b.co" {
		t.Error("unmasked viewers see the value")
	}
	if profiles.MaskValue("title", "Head of Procurement") != "Head of Procurement" {
		t.Error("titles are not sensitive")
	}
	for _, f := range []string{"email", "phone", "notes", "stated_needs", "commitments", "interests", "background_notes", "reputation_notes"} {
		if !profiles.IsSensitiveField(f) {
			t.Errorf("%s must be sensitive", f)
		}
	}
	// a snapshot never leaks raw values once masked
	raw := `{"survivor":{"email":"a@secret.example.com","phone":"+260977123456","notes":"private","first_name":"Bwalya"},"changes":[{"table":"profile_field_values","before":{"value":"x"}}]}`
	out := profiles.MaskSnapshotJSON(raw)
	for _, leak := range []string{"secret.example.com", "977123456", "private"} {
		if strings.Contains(out, leak) {
			t.Errorf("masked snapshot leaks %q: %s", leak, out)
		}
	}
	if !strings.Contains(out, "Bwalya") {
		t.Errorf("names stay visible: %s", out)
	}
}

func TestMatchResultReasonsAreMaskedForRestrictedViewers(t *testing.T) {
	m := &profiles.MatchResult{Level: profiles.MatchStrong, Candidates: []profiles.Candidate{
		{Name: "Bwalya Mwansa", Level: profiles.MatchStrong, Reasons: []string{profiles.ReasonEmail, profiles.ReasonSameCompany}},
		{Name: "Chanda", Level: profiles.MatchPossible, Reasons: []string{profiles.ReasonPhoneOtherName}},
	}}
	masked := m.MaskedForViewer(profiles.Actor{CanSeeSensitive: false})
	for _, c := range masked.Candidates {
		for _, r := range c.Reasons {
			if r == profiles.ReasonEmail || r == profiles.ReasonPhone || r == profiles.ReasonPhoneOtherName {
				t.Errorf("reason %s leaks which detail matched", r)
			}
		}
	}
	if m.Candidates[0].Reasons[0] != profiles.ReasonEmail {
		t.Error("the original result must not be modified")
	}
	same := m.MaskedForViewer(profiles.Actor{CanSeeSensitive: true})
	if same.Candidates[0].Reasons[0] != profiles.ReasonEmail {
		t.Error("privileged viewers keep the real reasons")
	}
}
