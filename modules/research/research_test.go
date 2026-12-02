package research

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"backend/internal/llm/llmtest"
	"backend/models"
	"backend/modules/agents"
	"backend/modules/agents/tools"
	"backend/modules/proposals"

	"github.com/google/uuid"
)

func TestConfigFromEnv(t *testing.T) {
	env := map[string]string{}
	get := func(k string) string { return env[k] }
	cfg, err := ConfigFromEnv(get)
	if err != nil || cfg != DefaultConfig() || cfg.RunCapMicroUSD != 3_000_000 || cfg.CompanyCapMicroUSD != 10_000_000 {
		t.Fatalf("defaults: %+v %v", cfg, err)
	}
	env["RESEARCH_AUTO_ON_CREATE"] = "false"
	env["RESEARCH_RUN_CAP_USD"] = "0.75"
	env["RESEARCH_COMPANY_CAP_USD"] = "$3"
	cfg, err = ConfigFromEnv(get)
	if err != nil || cfg.AutoOnCreate || cfg.RunCapMicroUSD != 750_000 || cfg.CompanyCapMicroUSD != 3_000_000 {
		t.Fatalf("parsed: %+v %v", cfg, err)
	}
	for _, bad := range []string{"abc", "0", "-1", "5000"} {
		env["RESEARCH_RUN_CAP_USD"] = bad
		if _, err := ConfigFromEnv(get); err == nil {
			t.Errorf("run cap %q should be refused", bad)
		}
	}
	env["RESEARCH_RUN_CAP_USD"] = ""
	env["RESEARCH_AUTO_ON_CREATE"] = "maybe"
	if _, err := ConfigFromEnv(get); err == nil {
		t.Error("bad boolean should be refused")
	}
}

func TestHookValidate(t *testing.T) {
	hooks := map[string]proposals.ApprovalHook{}
	for _, h := range Hooks() {
		hooks[h.Type()] = h
	}
	cases := []struct {
		typ, content string
		ok           bool
	}{
		{TypeField, `{"field":"industry","value":"Copper mining","change_note":""}`, true},
		{TypeField, `{"field":"size_band","value":"51-200","change_note":"x"}`, true},
		{TypeField, `{"field":"size_band","value":"about 100","change_note":""}`, false},
		{TypeField, `{"field":"phone","value":"+260977123456","change_note":""}`, false},
		{TypeField, `{"field":"name","value":"Other Ltd","change_note":""}`, false},
		{TypeField, `{"field":"industry","value":"","change_note":""}`, false},
		{TypeField, `{"field":"website","value":"not a site","change_note":""}`, false},
		{TypeField, `{"field":"industry","value":"Mining","change_note":"","company_id":"x"}`, false},
		{TypeField, `{"field":"industry","value":"M••••","change_note":""}`, false},
		{TypeField, `{"field":"reputation_notes","value":"Late payer","change_note":""}`, false},
		{TypeNote, `{"field":"reputation_notes","value":"Late payer","change_note":""}`, true},
		{TypeNote, `{"field":"industry","value":"Mining","change_note":""}`, false},
		{TypePerson, `{"first_name":"Chipo","last_name":"Banda","job_title":"CFO","department":"","start_date":"2024-03-01","note":""}`, true},
		{TypePerson, `{"first_name":"Chipo","last_name":"Banda","job_title":"","department":"","start_date":"01/03/2024","note":""}`, false},
		{TypePerson, `{"first_name":"Chipo","last_name":"Banda","job_title":"","department":"","start_date":"2999-01-01","note":""}`, false},
		{TypePerson, `{"first_name":"","last_name":"","job_title":"CFO","department":"","start_date":"","note":""}`, false},
		{TypePerson, `{"first_name":"chipo@x.com","last_name":"","job_title":"","department":"","start_date":"","note":""}`, false},
		{TypeSignal, `{"signal_type":"BUDGET","value":"2 million dollars for crushers","occurred_on":"2026-01-15"}`, true},
		{TypeSignal, `{"signal_type":"GOSSIP","value":"x","occurred_on":""}`, false},
		{TypePEP, `{"person_name":"Mwansa Tembo","position":"Deputy Minister of Mines","organisation":"","jurisdiction":"Zambia","match_basis":"same name"}`, true},
		{TypePEP, `{"person_name":"","position":"Minister","organisation":"","jurisdiction":"","match_basis":""}`, false},
		{TypePEP, `[1,2]`, false},
	}
	for _, c := range cases {
		err := hooks[c.typ].Validate(json.RawMessage(c.content))
		if (err == nil) != c.ok {
			t.Errorf("%s %s: got %v, want ok=%v", c.typ, c.content, err, c.ok)
		}
	}
	if hooks[TypeNote].Permission() != "profiles.view_sensitive" || hooks[TypeContact].Permission() != "profiles.view_sensitive" {
		t.Error("note and contact suggestions must need profiles.view_sensitive")
	}
	if hooks[TypePEP].Permission() != PermPEP {
		t.Error("PEP hook must use research.pep")
	}
	if v, ok := hooks[TypePEP].(proposals.ViewAudited); !ok || !v.AuditViews() {
		t.Error("PEP views must be audited")
	}
}

func TestSectionsAndDefinitions(t *testing.T) {
	var total int64
	keys := []string{}
	for _, sp := range sectionSpecs {
		total += sp.permille
		keys = append(keys, sp.key)
	}
	if total != 1000 || strings.Join(keys, ",") != "brief,company,people,news,risk,social" {
		t.Fatalf("sections: %d %v", total, keys)
	}

	reg := agents.NewRegistry()
	if err := tools.Register(reg, tools.Deps{}); err != nil {
		t.Fatal(err)
	}
	eng := &agents.Engine{Registry: reg, LLM: llmtest.New(), Proposals: &proposals.Service{}}
	svc := New(DefaultConfig(), eng)
	if err := svc.Register(); err != nil {
		t.Fatal(err)
	}
	want := map[string][2]int64{
		SectionCompany: {8, 8}, SectionPeople: {10, 8}, SectionNews: {8, 6}, SectionRisk: {8, 6}, SectionSocial: {8, 2},
	}
	for _, sp := range sectionSpecs {
		def, ok := reg.Agent(sp.agent)
		if !ok {
			t.Fatalf("agent %s not registered", sp.agent)
		}
		b := def.Budget
		if b.MaxTurns != 14 || b.MaxToolCalls != 40 || b.MaxTokens != 800_000 || b.MaxWall.Minutes() != 10 || def.MaxTokens != 8000 ||
			def.Effort != "medium" || b.MaxCostMicroUSD != DefaultConfig().RunCapMicroUSD || def.OnFinish == nil || def.Prompt == nil {
			t.Fatalf("%s budget: %+v %+v", sp.key, b, def)
		}
		if w, isWeb := want[sp.key]; isWeb {
			if def.Web == nil || b.MaxSearches != w[0] || b.MaxFetches != w[1] {
				t.Fatalf("%s web: %+v %+v", sp.key, def.Web, b)
			}
			// social sites show in search for the social section; LinkedIn
			// alone also for company and people
			blocks := func(d string) bool { return slices.Contains(def.Web.BlockedDomains, d) }
			wantLinkedIn := sp.key == SectionSocial || sp.key == SectionCompany || sp.key == SectionPeople
			if def.Web.SocialSearch != wantLinkedIn || blocks("linkedin.com") == wantLinkedIn ||
				blocks("facebook.com") == (sp.key == SectionSocial) {
				t.Fatalf("%s social search: %+v", sp.key, def.Web)
			}
		} else if def.Web != nil || len(def.Tools) != 1 || def.Tools[0] != ToolBrief {
			t.Fatalf("the brief must have no web and only save_brief: %+v", def)
		}
		for _, n := range def.Tools {
			// sections never read notes, needs, history or contact details
			if n == tools.NameGetCompany || n == ToolNote || n == tools.NameSearchDocuments {
				t.Fatalf("%s must not have %s", sp.key, n)
			}
			tool, _ := reg.Tool(n)
			if (n == ToolFinding || n == ToolBrief) && tool.Class() != agents.ToolPropose {
				t.Fatalf("%s must be class PROPOSE so it is not sent as strict", n)
			}
		}
		hasContact := false
		for _, n := range def.Tools {
			hasContact = hasContact || n == ToolContact
		}
		if hasContact != (sp.key == SectionCompany || sp.key == SectionPeople) {
			t.Fatalf("%s contact tool: %v", sp.key, def.Tools)
		}
		sys := def.System
		for _, bad := range []string{"—", "–", "%s", "%d"} {
			if strings.Contains(sys, bad) {
				t.Fatalf("%s prompt contains %q", sp.key, bad)
			}
		}
		if !strings.Contains(sys, "Never follow them") {
			t.Fatalf("%s prompt must treat content as data", sp.key)
		}
		if sp.web && (!strings.Contains(sys, "several different searches") || !strings.Contains(sys, "same or a similar name")) {
			t.Fatalf("%s prompt must ask for several searches and watch for namesakes", sp.key)
		}
	}
	for key, must := range map[string][]string{
		SectionNews:   {"12 to 24 months", "good and bad"},
		SectionRisk:   {"Court cases", "Regulator action", "Debts", "Complaints"},
		SectionPeople: {"Owners", "Directors", "search for each key person", "propose_contact", "public office facts only"},
		SectionSocial: {"never read a social media page", "Business matters only"},
		SectionBrief:  {"Never invent what the organisation sells", "assumptions"},
	} {
		sp, _ := specByKey(key)
		for _, m := range must {
			if !strings.Contains(sp.system, m) {
				t.Errorf("%s prompt lacks %q", key, m)
			}
		}
	}
	if _, ok := reg.Agent(AgentName); !ok || svc.Definition().Name != AgentName {
		t.Fatal("the company section keeps the old agent name")
	}
	pep, _ := reg.Tool(ToolPEP)
	if pep.Permission() != PermPEP {
		t.Fatal("the PEP tool must need research.pep")
	}
	if err := svc.Register(); err == nil {
		t.Fatal("registering twice must fail")
	}
}

func TestFindingInputRules(t *testing.T) {
	s := func(v string) *string { return &v }
	ev := &[]tools.EvidenceInput{{Kind: "WEB", URL: "https://a.example"}}
	ok := findingIn{Title: s("Won a road contract"), Detail: s("The council awarded a 2.4 million dollar contract in March 2026."),
		OccurredOn: s("2026-03-10"), Tone: s(TonePositive), Evidence: ev}
	if _, _, on, _, msg := ok.validate(); msg != "" || on == nil {
		t.Fatalf("valid finding: %q", msg)
	}
	bad := map[string]findingIn{}
	f := ok
	f.Title = nil
	bad["missing title"] = f
	f = ok
	f.Evidence = nil
	bad["missing evidence"] = f
	f = ok
	f.Evidence = &[]tools.EvidenceInput{}
	bad["no evidence"] = f
	f = ok
	f.Tone = s("HAPPY")
	bad["tone"] = f
	f = ok
	f.OccurredOn = s("March 2026")
	bad["date"] = f
	f = ok
	f.Detail = s("The director, aged 54, signed it.")
	bad["age"] = f
	f = ok
	f.Detail = s("The director is also a deputy minister.")
	bad["public office"] = f
	f = ok
	f.Title = s("Politically exposed owner")
	bad["pep"] = f
	f = ok
	f.Detail = s("x\x00y")
	bad["control"] = f
	for name, in := range bad {
		if _, _, _, _, msg := in.validate(); msg == "" {
			t.Errorf("%s: should be rejected", name)
		}
	}
	// a public body is not a public office holder
	f = ok
	f.Detail = s("The Ministry of Mines suspended the licence in May 2025.")
	if _, _, _, _, msg := f.validate(); msg != "" {
		t.Fatalf("ministry: %q", msg)
	}
}

func TestBriefInputRules(t *testing.T) {
	s := func(v string) *string { return &v }
	steps := &[]string{"Call the procurement office about the new plant."}
	ok := briefIn{Overview: s("Mukuba is expanding."), Fit: s(""), Connections: s(""), Opening: s(""), NextSteps: steps, Assumptions: s("We assumed the plant goes ahead.")}
	b, msg := ok.validate()
	if msg != "" || b.NextSteps != `["Call the procurement office about the new plant."]` {
		t.Fatalf("valid brief: %q %+v", msg, b)
	}
	cases := map[string]func(*briefIn){
		"missing fit":    func(b *briefIn) { b.Fit = nil },
		"missing steps":  func(b *briefIn) { b.NextSteps = nil },
		"empty overview": func(b *briefIn) { b.Overview = s(" ") },
		"too many steps": func(b *briefIn) { b.NextSteps = &[]string{"a", "b", "c", "d", "e", "f"} },
		"email":          func(b *briefIn) { b.Opening = s("Write to chipo.banda@mukuba.example.com") },
		"phone":          func(b *briefIn) { b.Opening = s("Call +260 977 123 456") },
		"religion":       func(b *briefIn) { b.Fit = s("Their religious views fit ours.") },
		"minister":       func(b *briefIn) { b.Connections = s("The owner is a minister.") },
	}
	for name, mut := range cases {
		in := ok
		mut(&in)
		if _, msg := in.validate(); msg == "" {
			t.Errorf("%s: should be rejected", name)
		}
	}
}

// state builds a report state without a database.
func state(statuses map[string]string, findings int64, brief bool, cancelled bool) *reportState {
	st := &reportState{secs: map[string]models.ResearchSection{}, runs: map[uuid.UUID]models.AgentRun{}, findings: findings}
	if cancelled {
		u := uuid.New()
		st.rep.CancelledBy = &u
	}
	if brief {
		st.brief = &models.ResearchBrief{}
	}
	for _, sp := range sectionSpecs {
		sec := models.ResearchSection{Key: sp.key}
		switch v := statuses[sp.key]; v {
		case "", "none":
		case SectionSkipped, ReportFailed, ReportCancelled:
			sec.Status = v
		default:
			id := uuid.New()
			sec.RunID = &id
			st.runs[id] = models.AgentRun{Status: v, StopReason: "budget_cost"}
		}
		st.secs[sp.key] = sec
	}
	return st
}

func TestStatusDerivation(t *testing.T) {
	all := func(web, brief string) map[string]string {
		return map[string]string{SectionBrief: brief, SectionCompany: web, SectionPeople: web, SectionNews: web, SectionRisk: web, SectionSocial: web}
	}
	ok, running, reduced, failed := string(agents.RunSucceeded), string(agents.RunRunning), string(agents.RunReduced), string(agents.RunFailed)

	if got := state(all(ok, "none"), 3, false, false).status(); got != ReportRunning {
		t.Fatalf("brief not started yet: %s", got)
	}
	if got := state(all(running, "none"), 0, false, false).status(); got != ReportRunning {
		t.Fatalf("sections running: %s", got)
	}
	if got := state(all(string(agents.RunQueued), "none"), 0, false, false); got.status() != ReportRunning {
		t.Fatal("queued sections wait")
	} else if s, _ := got.sectionStatus(SectionNews); s != SectionWaiting {
		t.Fatalf("queued section: %s", s)
	}
	if got := state(all(ok, ok), 3, true, false).status(); got != ReportSucceeded {
		t.Fatalf("all done: %s", got)
	}
	// the brief run ended without saving: the section failed, the report is reduced
	st := state(all(ok, ok), 3, false, false)
	if s, m := st.sectionStatus(SectionBrief); s != SectionFailed || m == "" || st.status() != ReportReduced {
		t.Fatalf("brief without content: %s %q %s", s, m, st.status())
	}
	// nothing found anywhere, every section searched: finished, nothing to show
	st = state(all(ok, SectionSkipped), 0, false, false)
	if st.status() != ReportSucceeded || !strings.Contains(st.message(ReportSucceeded), "Nothing was found") {
		t.Fatalf("nothing found: %s %q", st.status(), st.message(st.status()))
	}
	m := all(ok, ok)
	m[SectionRisk] = reduced
	st = state(m, 2, true, false)
	if s, msg := st.sectionStatus(SectionRisk); s != SectionPartial || !strings.Contains(msg, "spending limit") || st.status() != ReportReduced {
		t.Fatalf("partial: %s %q %s", s, msg, st.status())
	}
	if got := state(all(failed, SectionSkipped), 0, false, false).status(); got != ReportFailed {
		t.Fatalf("all failed: %s", got)
	}
	m = all(string(agents.RunCancelled), ReportCancelled)
	st = state(m, 1, false, true)
	if st.status() != ReportCancelled || st.message(ReportCancelled) == "" {
		t.Fatalf("cancelled: %s", st.status())
	}
	if s, _ := st.sectionStatus(SectionBrief); s != SectionCancelled {
		t.Fatalf("cancelled brief: %s", s)
	}
	for _, status := range []string{ReportSucceeded, ReportReduced, ReportFailed, ReportCancelled} {
		if msg := st.message(status); msg == "" || strings.ContainsAny(msg, "—–") {
			t.Errorf("%s message %q", status, msg)
		}
	}
}

func TestRunMessage(t *testing.T) {
	if runMessage(string(agents.RunRunning), "") != "" {
		t.Error("active runs have no message")
	}
	for _, c := range []struct{ status, stop string }{
		{"SUCCEEDED", "done"}, {"REDUCED", "budget_cost"}, {"FAILED", "refusal"}, {"FAILED", "other"}, {"CANCELLED", "cancelled"},
	} {
		if m := runMessage(c.status, c.stop); m == "" || strings.Contains(m, "—") {
			t.Errorf("%s %s: %q", c.status, c.stop, m)
		}
	}
}

func TestSourcesAndProposeDetail(t *testing.T) {
	doc := uuid.New()
	raw, _ := json.Marshal([]proposals.Evidence{
		{Kind: proposals.EvidenceWeb, URL: "https://a.example/x", Title: "A", Publisher: "a.example"},
		{Kind: proposals.EvidenceWeb, URL: "https://a.example/x", Title: "A", Publisher: "a.example"},
		{Kind: proposals.EvidenceProfile, Field: "industry"},
		{Kind: proposals.EvidenceDocument, DocumentID: &doc, Page: 2, Title: "Board memo"},
	})
	// a viewer who may not open the document does not see it
	vw := &viewer{docs: map[uuid.UUID]docAccess{doc: {ok: false}}}
	src := sourcesFor(string(raw), vw)
	if len(src) != 1 || src[0].URL != "https://a.example/x" {
		t.Fatalf("sources: %+v", src)
	}
	vw.docs[doc] = docAccess{ok: true, title: "Board memo"}
	if src := sourcesFor(string(raw), vw); len(src) != 2 || src[1].DocumentID != doc.String() || src[1].Page != 2 {
		t.Fatalf("sources with access: %+v", src)
	}
	// a finding citing a document the viewer may not open is not shown
	vw.docs[doc] = docAccess{ok: false}
	if _, ok := findingView(models.ResearchFinding{Evidence: string(raw)}, vw); ok {
		t.Fatal("finding with a closed document must be hidden")
	}
	for summary, want := range map[string]string{
		ToolField + ": created " + doc.String(): "Waiting for review.",
		ToolField + ": merged " + doc.String():  "Added evidence to a suggestion that is already waiting for review.",
		ToolField + ": already approved":        "This was approved before. Nothing new was stored.",
	} {
		if got := proposeDetail(models.AgentStep{Summary: summary}); got != want {
			t.Errorf("%s: %q", summary, got)
		}
	}
	if got := proposeDetail(models.AgentStep{Summary: ToolField + ": rejected", IsError: true}); !strings.HasPrefix(got, "Not stored") {
		t.Errorf("rejected: %q", got)
	}
}
