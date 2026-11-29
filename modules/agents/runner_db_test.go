package agents

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"backend/internal/llm"
	"backend/internal/llm/llmtest"
	"backend/internal/testdb"
	"backend/models"
	"backend/modules/proposals"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type rEnv struct {
	db       *gorm.DB
	tenant   uuid.UUID
	user     models.User
	finished []RunStatus
}

func rNewEnv(t *testing.T) *rEnv {
	t.Helper()
	db := testdb.NewBase(t)
	if err := db.AutoMigrate(&models.AgentRun{}, &models.AgentStep{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	tenant := uuid.New()
	return &rEnv{db: db, tenant: tenant, user: testdb.User(t, db, tenant.String(), "user")}
}

// engine builds an engine with one agent "test.run" using the given tools.
func (v *rEnv) engine(t *testing.T, fake *llmtest.Fake, budget Budget, tools ...Tool) *Engine {
	t.Helper()
	reg := NewRegistry()
	names := []string{}
	for _, tl := range tools {
		if err := reg.RegisterTool(tl); err != nil {
			t.Fatal(err)
		}
		names = append(names, tl.Name())
	}
	err := reg.RegisterAgent(Definition{
		Name: "test.run", Feature: "test", Role: llm.RoleLoop, System: "You are a test agent.",
		Tools: names, Budget: budget, MaxTokens: 1000, Permission: "documents.read",
		Prompt: func(ctx context.Context, tc ToolContext, input json.RawMessage) (string, error) {
			return "research " + string(input), nil
		},
		OnFinish: func(ctx context.Context, tc ToolContext, s RunStatus) error {
			v.finished = append(v.finished, s)
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	return &Engine{
		Registry:      reg,
		LLM:           fake,
		Models:        rModels{},
		HasPermission: func(*gorm.DB, uuid.UUID, string) (bool, error) { return true, nil },
		Now:           func() time.Time { return now },
	}
}

type rModels struct{}

func (rModels) Model(llm.ModelRole) string { return "claude-sonnet-5-5" }

func (v *rEnv) newRun(t *testing.T) uuid.UUID {
	t.Helper()
	run := models.AgentRun{
		TenantBaseModel: models.TenantBaseModel{TenantID: v.tenant.String()},
		Agent:           "test.run", Feature: "test", Status: string(RunQueued),
		StartedBy: v.user.ID, Reason: "test", Input: `{"name":"Acme"}`, Spent: "{}", Budget: "{}",
	}
	if err := v.db.Create(&run).Error; err != nil {
		t.Fatal(err)
	}
	return run.ID
}

func (v *rEnv) run(t *testing.T, id uuid.UUID) models.AgentRun {
	t.Helper()
	var r models.AgentRun
	if err := v.db.Where("id = ?", id).Take(&r).Error; err != nil {
		t.Fatal(err)
	}
	return r
}

func (v *rEnv) steps(t *testing.T, id uuid.UUID) []models.AgentStep {
	t.Helper()
	var s []models.AgentStep
	if err := v.db.Where("run_id = ?", id).Order("seq").Find(&s).Error; err != nil {
		t.Fatal(err)
	}
	return s
}

var rTestBudget = Budget{MaxTurns: 5, MaxWall: time.Minute}

func TestRExecuteSimpleSuccess(t *testing.T) {
	v := rNewEnv(t)
	fake := llmtest.New().PushResponses(llmtest.Text("done"))
	e := v.engine(t, fake, rTestBudget)
	id := v.newRun(t)

	if err := e.Execute(context.Background(), v.db, v.tenant, id); err != nil {
		t.Fatal(err)
	}
	r := v.run(t, id)
	if r.Status != string(RunSucceeded) || r.StopReason != StopDone || r.Model != "claude-sonnet-5-5" || r.Attempt != 1 || r.FinishedAt == nil || r.StartedAt == nil {
		t.Fatalf("run: %+v", r)
	}
	reqs := fake.Requests()
	if len(reqs) != 1 || reqs[0].Model != "claude-sonnet-5-5" || !reqs[0].CacheSystem || reqs[0].Server != nil || len(reqs[0].System) != 1 {
		t.Fatalf("request: %+v", reqs)
	}
	if reqs[0].Meta.RunID == nil || *reqs[0].Meta.RunID != id || reqs[0].Meta.Feature != "test" {
		t.Fatalf("meta: %+v", reqs[0].Meta)
	}
	if s := v.steps(t, id); len(s) != 2 || s[0].Kind != rKindNote || s[1].Kind != rKindModel {
		t.Fatalf("steps: %+v", s)
	}
	if len(v.finished) != 1 || v.finished[0] != RunSucceeded {
		t.Fatalf("OnFinish: %v", v.finished)
	}
	// a terminal run is left alone
	if err := e.Execute(context.Background(), v.db, v.tenant, id); err != nil || fake.Remaining() != 0 || len(fake.Requests()) != 1 {
		t.Fatalf("second Execute: %v", err)
	}
	if err := e.Execute(context.Background(), v.db, uuid.New(), id); !errors.Is(err, ErrRunNotFound) {
		t.Fatalf("other tenant: %v", err)
	}
}

func TestRExecuteToolRoundTrip(t *testing.T) {
	v := rNewEnv(t)
	var gotInput string
	tool := &rFakeTool{name: "lookup", call: func(ctx context.Context, tc ToolContext, in json.RawMessage) (ToolResult, error) {
		gotInput = string(in)
		if tc.Actor.User == nil || tc.Actor.TenantID != v.tenant.String() {
			t.Errorf("actor: %+v", tc.Actor)
		}
		return ToolResult{Content: "Acme is in Lusaka", Summary: "lookup acme",
			Sources: []proposals.Evidence{{Kind: proposals.EvidenceProfile, Field: "city"}}}, nil
	}}
	fake := llmtest.New().PushResponses(
		llmtest.ToolUses(
			llmtest.Call{ID: "t1", Name: "lookup", Input: map[string]any{"q": "acme"}},
			llmtest.Call{ID: "t2", Name: "nope", Input: map[string]any{}},
		),
		llmtest.Text("done"),
	)
	e := v.engine(t, fake, rTestBudget, tool)
	id := v.newRun(t)
	if err := e.Execute(context.Background(), v.db, v.tenant, id); err != nil {
		t.Fatal(err)
	}
	if gotInput != `{"q":"acme"}` {
		t.Fatalf("tool input: %s", gotInput)
	}
	r := v.run(t, id)
	if r.Status != string(RunSucceeded) {
		t.Fatalf("status %s %s", r.Status, r.StopReason)
	}
	var sp Spent
	_ = json.Unmarshal([]byte(r.Spent), &sp)
	if sp.Turns != 2 || sp.ToolCalls != 2 || sp.Tokens != 240 {
		t.Fatalf("spent: %+v", sp)
	}
	reqs := fake.Requests()
	if len(reqs) != 2 || len(reqs[0].Tools) != 1 || len(reqs[1].Messages) != 3 {
		t.Fatalf("requests: %d", len(reqs))
	}
	results := reqs[1].Messages[2].OfUser.Content
	if len(results) != 2 || results[0].OfToolResult.ToolUseID != "t1" || results[1].OfToolResult.ToolUseID != "t2" || !results[1].OfToolResult.IsError.Value {
		t.Fatalf("tool results: %s", rMustJSON(t, reqs[1].Messages[2]))
	}
	steps := v.steps(t, id)
	kinds := ""
	for _, s := range steps {
		kinds += s.Kind + " "
	}
	if kinds != "NOTE MODEL TOOL TOOL MODEL " {
		t.Fatalf("steps: %s", kinds)
	}
	if steps[2].IsError {
		t.Fatal("first tool should not be an error")
	}
	if !steps[3].IsError || !rHasSources(steps[2].Sources) {
		t.Fatalf("tool steps: %+v %+v", steps[2], steps[3])
	}
}

func TestRExecuteBudgetStopReduced(t *testing.T) {
	v := rNewEnv(t)
	tool := &rFakeTool{name: "lookup", call: func(ctx context.Context, tc ToolContext, in json.RawMessage) (ToolResult, error) {
		return ToolResult{Content: "x", Sources: []proposals.Evidence{{Kind: proposals.EvidenceWeb, URL: "https://a.example"}}}, nil
	}}
	fake := llmtest.New().PushResponses(llmtest.ToolUse("t1", "lookup", map[string]any{"q": "a"}))
	e := v.engine(t, fake, Budget{MaxTurns: 1, MaxWall: time.Minute}, tool)
	id := v.newRun(t)
	if err := e.Execute(context.Background(), v.db, v.tenant, id); err != nil {
		t.Fatal(err)
	}
	if r := v.run(t, id); r.Status != string(RunReduced) || r.StopReason != StopBudgetTurns {
		t.Fatalf("want REDUCED budget_turns, got %s %s", r.Status, r.StopReason)
	}

	// no results: FAILED with the stop reason
	v2 := rNewEnv(t)
	fake2 := llmtest.New().PushResponses(llmtest.ToolUse("t1", "lookup", map[string]any{"q": "a"}))
	e2 := v2.engine(t, fake2, Budget{MaxTurns: 1, MaxWall: time.Minute}, &rFakeTool{name: "lookup"})
	id2 := v2.newRun(t)
	if err := e2.Execute(context.Background(), v2.db, v2.tenant, id2); err != nil {
		t.Fatal(err)
	}
	if r := v2.run(t, id2); r.Status != string(RunFailed) || r.StopReason != StopBudgetTurns || r.ErrorKind != rErrKindBudget {
		t.Fatalf("want FAILED budget_turns, got %s %s %s", r.Status, r.StopReason, r.ErrorKind)
	}
}

func TestRExecuteRetryableWaitsAndResumes(t *testing.T) {
	v := rNewEnv(t)
	fake := llmtest.New()
	fake.PushResponses(llmtest.ToolUse("t1", "lookup", map[string]any{"q": "acme"}))
	fake.PushError(llm.KindRetryable, errors.New("overloaded"))
	tool := &rFakeTool{name: "lookup"}
	e := v.engine(t, fake, rTestBudget, tool)
	id := v.newRun(t)

	err := e.Execute(context.Background(), v.db, v.tenant, id)
	var we *WaitError
	if !errors.As(err, &we) || we.Delay != rBackoff(1) {
		t.Fatalf("want WaitError, got %v", err)
	}
	r := v.run(t, id)
	if r.Status != string(RunWaiting) || r.NextAttemptAt == nil || r.FinishedAt != nil {
		t.Fatalf("run: %+v", r)
	}
	failed := fake.Requests()[1].Messages

	// resume with a new provider script
	fake2 := llmtest.New().PushResponses(llmtest.Text("done"))
	e.LLM = fake2
	e.Models = nil // the pinned model must be used, not resolved again
	if err := e.Execute(context.Background(), v.db, v.tenant, id); err != nil {
		t.Fatal(err)
	}
	reqs := fake2.Requests()
	if len(reqs) != 1 || reqs[0].Model != "claude-sonnet-5-5" {
		t.Fatalf("resume requests: %+v", reqs)
	}
	if got, want := rMustJSON(t, reqs[0].Messages), rMustJSON(t, failed); got != want {
		t.Fatalf("resumed messages differ\n got: %s\nwant: %s", got, want)
	}
	r = v.run(t, id)
	if r.Status != string(RunSucceeded) || r.Attempt != 2 {
		t.Fatalf("after resume: %s attempt %d", r.Status, r.Attempt)
	}
	var sp Spent
	_ = json.Unmarshal([]byte(r.Spent), &sp)
	if sp.Turns != 2 || sp.ToolCalls != 1 {
		t.Fatalf("spent across attempts: %+v", sp)
	}
}

func TestRExecuteCancelled(t *testing.T) {
	v := rNewEnv(t)
	var id uuid.UUID
	tool := &rFakeTool{name: "lookup", call: func(ctx context.Context, tc ToolContext, in json.RawMessage) (ToolResult, error) {
		// a person cancels while the tool runs
		u := v.user.ID
		if err := v.db.Model(&models.AgentRun{}).Where("id = ?", id).Update("cancelled_by", &u).Error; err != nil {
			t.Error(err)
		}
		return ToolResult{Content: "x"}, nil
	}}
	fake := llmtest.New().PushResponses(llmtest.ToolUse("t1", "lookup", map[string]any{"q": "a"}), llmtest.Text("never"))
	e := v.engine(t, fake, rTestBudget, tool)
	id = v.newRun(t)
	if err := e.Execute(context.Background(), v.db, v.tenant, id); err != nil {
		t.Fatal(err)
	}
	if r := v.run(t, id); r.Status != string(RunCancelled) || r.StopReason != StopCancelled {
		t.Fatalf("want CANCELLED, got %s %s", r.Status, r.StopReason)
	}
	if len(fake.Requests()) != 1 {
		t.Fatalf("no model call after cancel, got %d", len(fake.Requests()))
	}
	if len(v.finished) != 1 || v.finished[0] != RunCancelled {
		t.Fatalf("OnFinish: %v", v.finished)
	}
}

func TestRExecuteForbiddenAndRefusal(t *testing.T) {
	v := rNewEnv(t)
	fake := llmtest.New()
	e := v.engine(t, fake, rTestBudget)
	e.HasPermission = func(*gorm.DB, uuid.UUID, string) (bool, error) { return false, nil }
	id := v.newRun(t)
	if err := e.Execute(context.Background(), v.db, v.tenant, id); err != nil {
		t.Fatal(err)
	}
	if r := v.run(t, id); r.Status != string(RunFailed) || r.ErrorKind != rErrKindForbidden || len(fake.Requests()) != 0 {
		t.Fatalf("forbidden: %s %s", r.Status, r.ErrorKind)
	}

	fake2 := llmtest.New().Push(llmtest.Refusal(), &llm.Error{Kind: llm.KindRefusal, Err: errors.New("refused")})
	e2 := v.engine(t, fake2, rTestBudget)
	id2 := v.newRun(t)
	if err := e2.Execute(context.Background(), v.db, v.tenant, id2); err != nil {
		t.Fatal(err)
	}
	if r := v.run(t, id2); r.Status != string(RunFailed) || r.ErrorKind != rErrKindRefusal {
		t.Fatalf("refusal: %s %s", r.Status, r.ErrorKind)
	}
}

func TestRExecuteWebSources(t *testing.T) {
	v := rNewEnv(t)
	resp := llmtest.Text("done")
	raw := `{"id":"msg_w","type":"message","role":"assistant","model":"claude-sonnet-5-5","stop_reason":"end_turn","usage":{"input_tokens":10,"output_tokens":5},
"content":[{"type":"server_tool_use","id":"s1","name":"web_search","input":{"query":"acme"}},
{"type":"web_search_tool_result","tool_use_id":"s1","content":[{"type":"web_search_result","url":"https://acme.example/","title":"Acme","encrypted_content":"x"}]},
{"type":"text","text":"Acme is a company."}]}`
	if err := json.Unmarshal([]byte(raw), resp.Message); err != nil {
		t.Fatal(err)
	}
	fake := llmtest.New().PushResponses(resp)
	e := v.engine(t, fake, Budget{MaxTurns: 3, MaxWall: time.Minute, MaxSearches: 4, MaxFetches: 2})
	def, _ := e.Registry.Agent("test.run")
	def.Name, def.Web = "test.web", &WebAccess{}
	if err := e.Registry.RegisterAgent(def); err != nil {
		t.Fatal(err)
	}
	id := v.newRun(t)
	v.db.Model(&models.AgentRun{}).Where("id = ?", id).Update("agent", "test.web")
	if err := e.Execute(context.Background(), v.db, v.tenant, id); err != nil {
		t.Fatal(err)
	}
	req := fake.Requests()[0]
	if req.Server == nil || req.Server.MaxSearches != 4 || len(req.Server.BlockedDomains) == 0 || len(req.Server.AllowedDomains) != 0 {
		t.Fatalf("server tools: %+v", req.Server)
	}
	steps := v.steps(t, id)
	if len(steps) != 3 || steps[2].Kind != rKindServerTool || steps[2].Name != "web_search" || !rHasSources(steps[2].Sources) {
		t.Fatalf("steps: %+v", steps)
	}
	var ev []proposals.Evidence
	_ = json.Unmarshal([]byte(steps[2].Sources), &ev)
	if ev[0].StepID == nil || *ev[0].StepID != steps[2].ID || ev[0].URL != "https://acme.example/" {
		t.Fatalf("evidence: %+v", ev)
	}
	var sp Spent
	_ = json.Unmarshal([]byte(v.run(t, id).Spent), &sp)
	if sp.Searches != 1 {
		t.Fatalf("searches: %+v", sp)
	}
}
