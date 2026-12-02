package research

import (
	"encoding/json"
	"testing"

	"backend/modules/agents"
	"backend/modules/proposals"
)

func TestContactEmailMustStandWholeInTheText(t *testing.T) {
	for _, c := range []struct {
		text, email string
		want        bool
	}{
		{"Email: chipo.banda@mukuba.example.com", "chipo.banda@mukuba.example.com", true},
		{"Write to Chipo.Banda@Mukuba.Example.com.", "chipo.banda@mukuba.example.com", true},
		{"<mailto:info@mukuba.example.com>, or call", "info@mukuba.example.com", true},
		{"(info@mukuba.example.com)", "INFO@mukuba.example.com", true},
		{"chipo.banda@mukuba.example.com", "banda@mukuba.example.com", false},
		{"chipo.banda@mukuba.example.com.zm", "chipo.banda@mukuba.example.com", false},
		{"chipo.banda@mukuba.example.community", "chipo.banda@mukuba.example.com", false},
		{"chipo.banda [at] mukuba.example.com", "chipo.banda@mukuba.example.com", false},
		{"chipo...@mukuba.example.com", "chipo@mukuba.example.com", false},
		{"Chipo Banda, Mukuba", "chipo.banda@mukuba.example.com", false},
		{"", "a@b.com", false},
		{"a@b.com", "", false},
	} {
		if got := containsEmail(c.text, c.email); got != c.want {
			t.Errorf("containsEmail(%q, %q) = %v", c.text, c.email, got)
		}
	}
}

func TestContactPhoneIsComparedByWholeDigitGroups(t *testing.T) {
	for _, c := range []struct {
		text, phone string
		want        bool
	}{
		{"Tel: +260 977 123 456", "+260977123456", true},
		{"Tel: +260-977-123456.", "+260 977 123 456", true},
		{"Tel: (0977) 123 456", "0977 123 456", true},
		{"0977 123 456 / 0966 111 222", "0966111222", true},
		{"Phone 0977 123 456 0966 111 222", "0977123456", true},
		{"+260 977 123 456", "977 123 456", true},
		// a different way of writing the number is not the number in the text
		{"Tel: 0977 123 456", "+260977123456", false},
		// part of a longer group
		{"Tel: 0977123456", "977123456", false},
		{"Account 120977123456789", "0977123456", false},
		// put together from two places
		{"0977 ... 123 456", "0977123456", false},
		{"0977…123456", "0977123456", false},
		{"0977 then 123 456", "0977123456", false},
		{"Tel: 0977 123 457", "0977123456", false},
		{"no numbers here", "0977123456", false},
	} {
		if got := containsPhone(c.text, digitsOf(c.phone)); got != c.want {
			t.Errorf("containsPhone(%q, %q) = %v", c.text, c.phone, got)
		}
	}
}

func TestContactContentRules(t *testing.T) {
	base := func() map[string]any {
		return map[string]any{"first_name": "Chipo", "last_name": "Banda", "job_title": "Finance Director", "email": "chipo@mukuba.example.com",
			"phone": "+260 977 123 456", "profile_url": "https://zm.linkedin.com/in/chipo-banda", "note": "Company contact page."}
	}
	check := func(name string, ok bool, change map[string]any) {
		t.Helper()
		m := base()
		for k, v := range change {
			m[k] = v
		}
		raw, _ := json.Marshal(m)
		if err := (contactHook{}).Validate(raw); (err == nil) != ok {
			t.Errorf("%s: %v", name, err)
		}
	}
	check("a full contact", true, nil)
	check("only a profile", true, map[string]any{"email": "", "phone": ""})
	check("a company contact", true, map[string]any{"first_name": "", "last_name": "", "profile_url": ""})
	check("nothing to record", false, map[string]any{"email": "", "phone": "", "profile_url": ""})
	check("a company contact with a profile", false, map[string]any{"first_name": " ", "last_name": ""})
	check("two addresses", false, map[string]any{"email": "a@x.com, b@x.com"})
	check("a display name", false, map[string]any{"email": "Chipo <chipo@x.com>"})
	check("no domain ending", false, map[string]any{"email": "chipo@localhost"})
	check("words as a phone", false, map[string]any{"phone": "call 0977 123 456"})
	check("too short", false, map[string]any{"phone": "12345"})
	check("two numbers", false, map[string]any{"phone": "0977 123 456 / 0966 111 222"})
	check("another site", false, map[string]any{"profile_url": "https://example.com/in/chipo"})
	check("a look-alike site", false, map[string]any{"profile_url": "https://evillinkedin.com/in/chipo"})
	check("the home page", false, map[string]any{"profile_url": "https://www.linkedin.com/"})
	check("not a web address", false, map[string]any{"profile_url": "linkedin.com/in/chipo"})
	check("an address in the name", false, map[string]any{"last_name": "chipo@x.com"})
	check("a number in the title", false, map[string]any{"job_title": "Director 0977 123 456"})
	check("a masked value", false, map[string]any{"phone": "••••••56"})
	check("an extra key", false, map[string]any{"company_id": "x"})
}

func TestContactToolShape(t *testing.T) {
	tool, err := newContactTool(&proposals.Service{})
	if err != nil {
		t.Fatal(err)
	}
	if tool.Name() != ToolContact || tool.Class() != agents.ToolPropose || tool.Permission() != "" || !tool.PersonalData() {
		t.Fatalf("tool: %s %s %q %v", tool.Name(), tool.Class(), tool.Permission(), tool.PersonalData())
	}
	h := contactHook{}
	if h.Type() != TypeContact || h.Permission() != "profiles.view_sensitive" {
		t.Fatalf("hook: %s %s", h.Type(), h.Permission())
	}
}
