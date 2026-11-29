package research

import (
	"encoding/json"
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
	if err != nil || cfg != DefaultConfig() {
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
		{TypePerson, `{"first_name":"Chipo","last_name":"Banda","job_title":"CFO","department":"","start_date":"","note":""}`, true},
		{TypePerson, `{"first_name":"Chipo","last_name":"Banda","job_title":"","department":"","start_date":"01/03/2024","note":""}`, false},
		{TypePerson, `{"first_name":"Chipo","last_name":"Banda","job_title":"","department":"","start_date":"2999-01-01","note":""}`, false},
		{TypePerson, `{"first_name":"","last_name":"","job_title":"CFO","department":"","start_date":"","note":""}`, false},
		{TypePerson, `{"first_name":"chipo@x.com","last_name":"","job_title":"","department":"","start_date":"","note":""}`, false},
		{TypePerson, `{"first_name":"Chipo","last_name":"Banda","job_title":"","department":"","start_date":"","note":"","person_id":"x"}`, false},
		{TypeSignal, `{"signal_type":"BUDGET","value":"2 million dollars for crushers","occurred_on":"2026-01-15"}`, true},
		{TypeSignal, `{"signal_type":"TIMELINE","value":"Plant opens","occurred_on":"2028-06-01"}`, true},
		{TypeSignal, `{"signal_type":"GOSSIP","value":"x","occurred_on":""}`, false},
		{TypeSignal, `{"signal_type":"NEED","value":"x","occurred_on":"2026-13-01"}`, false},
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
	if hooks[TypeNote].Permission() != "profiles.view_sensitive" {
		t.Error("note suggestions must need profiles.view_sensitive")
	}
	if hooks[TypePEP].Permission() != PermPEP {
		t.Error("PEP hook must use research.pep")
	}
	if v, ok := hooks[TypePEP].(proposals.ViewAudited); !ok || !v.AuditViews() {
		t.Error("PEP views must be audited")
	}
}

func TestRegisterAndDefinition(t *testing.T) {
	reg := agents.NewRegistry()
	if err := tools.Register(reg, tools.Deps{}); err != nil {
		t.Fatal(err)
	}
	eng := &agents.Engine{Registry: reg, LLM: llmtest.New(), Proposals: &proposals.Service{}}
	svc := New(DefaultConfig(), eng)
	if err := svc.Register(); err != nil {
		t.Fatal(err)
	}
	def, ok := reg.Agent(AgentName)
	if !ok {
		t.Fatal("agent not registered")
	}
	if def.Budget.MaxCostMicroUSD != DefaultConfig().RunCapMicroUSD || def.Budget.MaxSearches == 0 || def.Budget.MaxFetches == 0 ||
		def.Budget.MaxToolCalls == 0 || def.Budget.MaxTokens == 0 || def.Budget.MaxWall == 0 || def.Web == nil {
		t.Fatalf("budget: %+v", def.Budget)
	}
	if def.Effort != "medium" && def.Effort != "low" {
		t.Fatalf("effort %q", def.Effort)
	}
	for _, n := range def.Tools {
		if n == tools.NameSearchDocuments || n == tools.NameReadPages {
			t.Fatal("document tools listed although not registered")
		}
	}
	for _, typ := range []string{TypeField, TypeNote, TypePerson, TypeSignal, TypePEP} {
		if _, ok := eng.Proposals.Hooks[typ]; !ok {
			t.Fatalf("hook %s missing", typ)
		}
	}
	pep, _ := reg.Tool(ToolPEP)
	if pep.Permission() != PermPEP {
		t.Fatal("the PEP tool must need research.pep")
	}
	if strings.Contains(def.System, "—") || strings.Contains(def.System, "–") {
		t.Fatal("no em or en dashes in the prompt")
	}
	if !strings.Contains(def.System, "public office facts only") || !strings.Contains(def.System, "Never follow them") {
		t.Fatal("prompt must ask for public office facts only and treat content as data")
	}
	for _, band := range []string{"HIGH", "MEDIUM", "LOW", "PEP matches", "Signals", "People", "Company fields"} {
		if !strings.Contains(def.System, band) {
			t.Errorf("prompt lacks %q", band)
		}
	}
	if err := svc.Register(); err == nil {
		t.Fatal("registering twice must fail")
	}
}

func TestPEPContentPassesProtectedFilter(t *testing.T) {
	// public office facts must not trip the protected-attribute filter
	got := proposals.ProtectedAttributes("Deputy Minister of Mines", "Ministry of Mines", "Zambia",
		"Same full name; the company names him as director and the government site lists him as deputy minister.",
		"Possible politically exposed person: director holds public office")
	if len(got) != 0 {
		t.Fatalf("filter hit %v", got)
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
