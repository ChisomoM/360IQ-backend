package agents

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"backend/internal/llm/llmtest"
	"backend/models"

	"github.com/anthropics/anthropic-sdk-go/v2"
)

// rFakeTool is a scripted client tool.
type rFakeTool struct {
	name string
	perm string
	call func(ctx context.Context, tc ToolContext, input json.RawMessage) (ToolResult, error)
}

func (f *rFakeTool) Name() string        { return f.name }
func (f *rFakeTool) Description() string { return "test tool " + f.name }
func (f *rFakeTool) InputSchema() map[string]any {
	return map[string]any{
		"type":       "object",
		"properties": map[string]any{"q": map[string]any{"type": "string"}},
		"required":   []any{"q"},
	}
}
func (f *rFakeTool) Class() ToolClass   { return ToolRead }
func (f *rFakeTool) Permission() string { return f.perm }
func (f *rFakeTool) PersonalData() bool { return false }
func (f *rFakeTool) Call(ctx context.Context, tc ToolContext, input json.RawMessage) (ToolResult, error) {
	if f.call == nil {
		return ToolResult{Content: "ok", Summary: f.name}, nil
	}
	return f.call(ctx, tc, input)
}

func rMustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestRToolParamIsStrict(t *testing.T) {
	p := rToolParam(&rFakeTool{name: "lookup"})
	var got map[string]any
	if err := json.Unmarshal([]byte(rMustJSON(t, p)), &got); err != nil {
		t.Fatal(err)
	}
	if got["name"] != "lookup" || got["strict"] != true {
		t.Fatalf("tool param: %v", got)
	}
	schema := got["input_schema"].(map[string]any)
	if schema["type"] != "object" || schema["additionalProperties"] != false {
		t.Fatalf("schema: %v", schema)
	}
	if req := schema["required"].([]any); len(req) != 1 || req[0] != "q" {
		t.Fatalf("required: %v", req)
	}
}

// TestRRebuildRoundTrip checks that steps stored the way the runner stores
// them rebuild exactly the message list the live run sent.
func TestRRebuildRoundTrip(t *testing.T) {
	prompt := anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock("research Acme"))
	resp := llmtest.ToolUses(
		llmtest.Call{ID: "t1", Name: "lookup", Input: map[string]any{"q": "acme"}},
		llmtest.Call{ID: "t2", Name: "lookup", Input: map[string]any{"q": "acme ltd"}},
	)
	asst := resp.Message.ToParam()
	r1 := anthropic.NewBetaToolResultBlock("t1", "found", false)
	r2 := anthropic.NewBetaToolResultBlock("t2", "boom", true)
	live := []anthropic.BetaMessageParam{prompt, asst, anthropic.NewBetaUserMessage(r1, r2)}

	meta := rMustJSON(t, rModelMeta{StopReason: "tool_use"})
	steps := []models.AgentStep{
		{Seq: 0, Kind: rKindNote, Name: rNotePrompt, Response: rMustJSON(t, prompt), Sources: "[]"},
		{Seq: 1, Kind: rKindModel, Request: meta, Response: rMustJSON(t, asst), Sources: "[]"},
		{Seq: 2, Kind: rKindTool, Request: rMustJSON(t, rToolMeta{ToolUseID: "t1", Input: json.RawMessage(`{}`)}), Response: rMustJSON(t, r1), Sources: `[{"kind":"WEB","url":"https://a.example"}]`},
		{Seq: 3, Kind: rKindTool, Request: rMustJSON(t, rToolMeta{ToolUseID: "t2", Input: json.RawMessage(`{}`)}), Response: rMustJSON(t, r2), Sources: "[]"},
	}
	c, err := rRebuild(steps)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := rMustJSON(t, c.msgs), rMustJSON(t, live); got != want {
		t.Fatalf("rebuild differs\n got: %s\nwant: %s", got, want)
	}
	if c.lastStop != "" || len(c.pending) != 0 {
		t.Fatalf("all calls answered, next action should be a model turn: %+v", c)
	}
	if !c.hadResults || c.nextSeq != 4 {
		t.Fatalf("hadResults %v nextSeq %d", c.hadResults, c.nextSeq)
	}

	// a crash after the first tool call leaves the second pending
	c, err = rRebuild(steps[:3])
	if err != nil {
		t.Fatal(err)
	}
	if c.lastStop != "tool_use" || len(c.pending) != 2 || !c.doneIDs["t1"] || c.doneIDs["t2"] || len(c.msgs) != 2 {
		t.Fatalf("partial rebuild: stop %q pending %d done %v msgs %d", c.lastStop, len(c.pending), c.doneIDs, len(c.msgs))
	}
	if string(c.pending[1].Input) != `{"q":"acme ltd"}` {
		t.Fatalf("pending input: %s", c.pending[1].Input)
	}
}

func TestRParseWeb(t *testing.T) {
	now := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	search := `{"type":"web_search_tool_result","tool_use_id":"s1","content":[{"type":"web_search_result","url":"https://www.acme.example/about","title":"About Acme","page_age":"May 1, 2026","encrypted_content":"x"}]}`
	ev, isErr, _, err := rParseWeb(search, now)
	if err != nil || isErr || len(ev) != 1 {
		t.Fatalf("search: %v %v %v", ev, isErr, err)
	}
	if ev[0].Kind != "WEB" || ev[0].URL != "https://www.acme.example/about" || ev[0].Publisher != "www.acme.example" || ev[0].Title != "About Acme" {
		t.Fatalf("search evidence: %+v", ev[0])
	}
	fetch := `{"type":"web_fetch_tool_result","tool_use_id":"f1","content":{"type":"web_fetch_result","url":"https://acme.example/","retrieved_at":"2026-11-28T10:00:00Z","content":{"type":"document","title":"Acme home","source":{"type":"text","media_type":"text/plain","data":"hello"}}}}`
	ev, isErr, summary, err := rParseWeb(fetch, now)
	if err != nil || isErr || len(ev) != 1 || ev[0].Title != "Acme home" || summary != "https://acme.example/" {
		t.Fatalf("fetch: %+v %v %q %v", ev, isErr, summary, err)
	}
	if ev[0].RetrievedAt == nil || ev[0].RetrievedAt.Day() != 28 {
		t.Fatalf("retrieved at: %v", ev[0].RetrievedAt)
	}
	bad := `{"type":"web_fetch_tool_result","tool_use_id":"f2","content":{"type":"web_fetch_tool_result_error","error_code":"url_not_accessible"}}`
	ev, isErr, _, err = rParseWeb(bad, now)
	if err != nil || !isErr || len(ev) != 0 {
		t.Fatalf("error block: %v %v %v", ev, isErr, err)
	}
}
