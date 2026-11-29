package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"backend/internal/llm"
	"backend/internal/llm/llmtest"
	"backend/models"
	"backend/modules/proposals"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/embedded"
	"go.opentelemetry.io/otel/trace/noop"
	"gorm.io/gorm"
)

// rRecorder is a minimal recording TracerProvider.
type rRecorder struct {
	embedded.TracerProvider
	mu    sync.Mutex
	spans []*rRecSpan
}

func (p *rRecorder) Tracer(scope string, _ ...trace.TracerOption) trace.Tracer {
	return &rRecTracer{p: p, scope: scope}
}

type rRecTracer struct {
	embedded.Tracer
	p     *rRecorder
	scope string
}

func (t *rRecTracer) Start(ctx context.Context, name string, opts ...trace.SpanStartOption) (context.Context, trace.Span) {
	cfg := trace.NewSpanStartConfig(opts...)
	parent := trace.SpanContextFromContext(ctx)
	t.p.mu.Lock()
	defer t.p.mu.Unlock()
	n := len(t.p.spans) + 1
	traceID := parent.TraceID()
	if !parent.IsValid() {
		traceID = trace.TraceID{1, byte(n >> 8), byte(n)}
	}
	s := &rRecSpan{
		p: t.p, name: name, parent: parent.SpanID(), attrs: map[attribute.Key]attribute.Value{},
		sc: trace.NewSpanContext(trace.SpanContextConfig{TraceID: traceID, SpanID: trace.SpanID{2, byte(n >> 8), byte(n)}}),
	}
	s.text = append(s.text, t.scope, name)
	for _, a := range cfg.Attributes() {
		s.attrs[a.Key] = a.Value
	}
	t.p.spans = append(t.p.spans, s)
	return trace.ContextWithSpan(ctx, s), s
}

type rRecSpan struct {
	embedded.Span
	p       *rRecorder
	name    string
	sc      trace.SpanContext
	parent  trace.SpanID
	attrs   map[attribute.Key]attribute.Value
	text    []string // every free string the span was given, besides attributes
	status  codes.Code
	desc    string
	events  int
	records int
	ended   bool
}

func (s *rRecSpan) End(...trace.SpanEndOption) { s.lock(func() { s.ended = true }) }
func (s *rRecSpan) IsRecording() bool          { return true }
func (s *rRecSpan) SpanContext() trace.SpanContext {
	return s.sc
}
func (s *rRecSpan) TracerProvider() trace.TracerProvider { return s.p }
func (s *rRecSpan) SetName(n string) {
	s.lock(func() { s.name = n; s.text = append(s.text, n) })
}
func (s *rRecSpan) SetStatus(c codes.Code, d string) {
	s.lock(func() { s.status, s.desc = c, d; s.text = append(s.text, d) })
}
func (s *rRecSpan) SetAttributes(kv ...attribute.KeyValue) {
	s.lock(func() {
		for _, a := range kv {
			s.attrs[a.Key] = a.Value
		}
	})
}
func (s *rRecSpan) AddEvent(name string, opts ...trace.EventOption) {
	s.lock(func() {
		s.events++
		s.text = append(s.text, name, fmt.Sprint(trace.NewEventConfig(opts...)))
	})
}
func (s *rRecSpan) AddLink(l trace.Link) {
	s.lock(func() { s.text = append(s.text, fmt.Sprint(l)) })
}
func (s *rRecSpan) RecordError(err error, _ ...trace.EventOption) {
	s.lock(func() { s.records++; s.text = append(s.text, fmt.Sprint(err)) })
}
func (s *rRecSpan) lock(fn func()) {
	s.p.mu.Lock()
	defer s.p.mu.Unlock()
	fn()
}

func (s *rRecSpan) attr(k string) string { return s.attrs[attribute.Key(k)].Emit() }

func (s *rRecSpan) dump() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s | %s", s.name, strings.Join(s.text, " | "))
	for k, v := range s.attrs {
		fmt.Fprintf(&b, " | %s=%s", k, v.Emit())
	}
	return b.String()
}

// ofRun returns the spans that carry the run id.
func (p *rRecorder) ofRun(id uuid.UUID) []*rRecSpan {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []*rRecSpan
	for _, s := range p.spans {
		if s.attr("gen_ai.conversation.id") == id.String() {
			out = append(out, s)
		}
	}
	return out
}

func rNamed(spans []*rRecSpan, name string) []*rRecSpan {
	var out []*rRecSpan
	for _, s := range spans {
		if s.name == name {
			out = append(out, s)
		}
	}
	return out
}

func rRecordSpans(t *testing.T) *rRecorder {
	t.Helper()
	rec := &rRecorder{}
	otel.SetTracerProvider(rec)
	t.Cleanup(func() { otel.SetTracerProvider(noop.NewTracerProvider()) })
	return rec
}

// rAssertClean fails when any span holds content. Every piece of content in
// these tests contains "SECRET", "Mwansa" or "@".
func rAssertClean(t *testing.T, rec *rRecorder, forbidden ...string) {
	t.Helper()
	rec.mu.Lock()
	defer rec.mu.Unlock()
	forbidden = append(forbidden, "SECRET", "Mwansa", "@")
	for _, s := range rec.spans {
		d := s.dump()
		for _, f := range forbidden {
			if strings.Contains(d, f) {
				t.Errorf("span holds %q: %s", f, d)
			}
		}
		if s.events != 0 || s.records != 0 {
			t.Errorf("span has events or recorded errors: %s", d)
		}
		if !s.ended {
			t.Errorf("span not ended: %s", d)
		}
	}
}

func TestRSpansTreeAndNoContent(t *testing.T) {
	rec := rRecordSpans(t)
	v := rNewEnv(t)
	const secret = "SECRET Chanda Mwansa chanda@example.com"

	nested := llmtest.New().PushResponses(llmtest.Text(secret))
	lookup := &rFakeTool{name: "lookup", call: func(ctx context.Context, tc ToolContext, in json.RawMessage) (ToolResult, error) {
		// a tool that reads with the model: its call belongs under the tool span
		meta := llm.CallMeta{TenantID: v.tenant.String(), Feature: "test.read", RunID: &tc.RunID}
		if _, err := llm.Traced(nested, nil).Turn(ctx, llm.TurnRequest{Meta: meta, Model: "claude-haiku-5-5"}); err != nil {
			return ToolResult{}, err
		}
		return ToolResult{Content: secret, Summary: secret,
			Sources: []proposals.Evidence{{Kind: proposals.EvidenceWeb, URL: "https://SECRET.example", Title: secret, Quote: secret}}}, nil
	}}
	boom := &rFakeTool{name: "boom", call: func(context.Context, ToolContext, json.RawMessage) (ToolResult, error) {
		return ToolResult{}, errors.New(secret)
	}}
	soft := &rFakeTool{name: "soft", call: func(context.Context, ToolContext, json.RawMessage) (ToolResult, error) {
		return ToolResult{Content: secret, IsError: true, Summary: secret}, nil
	}}
	locked := &rFakeTool{name: "locked", perm: "test.locked"}

	first := llmtest.Text("x")
	content := []map[string]any{
		{"type": "text", "text": secret},
		{"type": "server_tool_use", "id": "srvtoolu_1", "name": "web_search", "input": map[string]any{"query": secret}},
		{"type": "web_search_tool_result", "tool_use_id": "srvtoolu_1", "content": []map[string]any{
			{"type": "web_search_result", "url": "https://example.com/SECRET", "title": secret, "encrypted_content": "SECRET"}}},
	}
	for i, name := range []string{"lookup", "boom", "soft", "locked", "SECRET_made_up_tool"} {
		content = append(content, map[string]any{"type": "tool_use", "id": fmt.Sprintf("toolu_%d", i), "name": name, "input": map[string]any{"q": secret}})
	}
	raw, err := json.Marshal(map[string]any{"id": "msg_1", "type": "message", "role": "assistant", "model": "claude-sonnet-5-5",
		"stop_reason": "tool_use", "usage": map[string]any{"input_tokens": 1, "output_tokens": 1}, "content": content})
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, first.Message); err != nil {
		t.Fatal(err)
	}
	llmtest.WithUsage(first, llm.Usage{InputTokens: 100, OutputTokens: 20, CacheReadTokens: 7, CacheWriteTokens: 3, CostMicroUSD: 42})

	fake := llmtest.New().PushResponses(first).PushError(llm.KindRetryable, errors.New("503 body: "+secret))
	e := v.engine(t, fake, rTestBudget, lookup, boom, soft, locked)
	e.HasPermission = func(_ *gorm.DB, _ uuid.UUID, code string) (bool, error) { return code != "test.locked", nil }
	def, _ := e.Registry.Agent("test.run")
	def.Name, def.System, def.Web = "test.trace", secret, &WebAccess{}
	def.Budget = Budget{MaxTurns: 5, MaxWall: time.Minute, MaxSearches: 3, MaxFetches: 3}
	def.Prompt = func(context.Context, ToolContext, json.RawMessage) (string, error) { return secret, nil }
	if err := e.Registry.RegisterAgent(def); err != nil {
		t.Fatal(err)
	}
	id := v.newRun(t)
	if err := v.db.Model(&models.AgentRun{}).Where("id = ?", id).
		Updates(map[string]any{"agent": "test.trace", "reason": secret, "input": `{"name":"SECRET"}`}).Error; err != nil {
		t.Fatal(err)
	}

	var we *WaitError
	if err := e.Execute(context.Background(), v.db, v.tenant, id); !errors.As(err, &we) {
		t.Fatalf("want WaitError, got %v", err)
	}
	// the lead may hand the engine a client that is traced already
	e.LLM = llm.Traced(llmtest.New().PushResponses(llmtest.Text(secret)), nil)
	if err := e.Execute(context.Background(), v.db, v.tenant, id); err != nil {
		t.Fatal(err)
	}
	if r := v.run(t, id); r.Status != string(RunSucceeded) {
		t.Fatalf("status %s %s", r.Status, r.StopReason)
	}

	spans := rec.ofRun(id)
	runs := rNamed(spans, "invoke_agent test.trace")
	if len(runs) != 2 {
		t.Fatalf("run spans: %d", len(runs))
	}
	for i, want := range []struct{ status, errType, attempt string }{{"WAITING", "retryable", "1"}, {"SUCCEEDED", "", "2"}} {
		s := runs[i]
		if s.parent.IsValid() || s.attr("gen_ai.operation.name") != "invoke_agent" || s.attr("gen_ai.agent.name") != "test.trace" ||
			s.attr("iq360.run.status") != want.status || s.attr("iq360.run.attempt") != want.attempt ||
			s.attr("gen_ai.request.model") != "claude-sonnet-5-5" || s.attr("iq360.tenant.id") != v.tenant.String() {
			t.Errorf("run span %d: %s", i, s.dump())
		}
		if want.errType != "" && (s.status != codes.Error || s.desc != want.errType) || want.errType == "" && s.status != codes.Unset {
			t.Errorf("run span %d status: %v %q", i, s.status, s.desc)
		}
	}

	// one span per model turn of the runner, also with a pre-wrapped client
	chats := rNamed(spans, "chat claude-sonnet-5-5")
	if len(chats) != 3 {
		t.Fatalf("model spans: %d", len(chats))
	}
	for i, run := range []*rRecSpan{runs[0], runs[0], runs[1]} {
		if chats[i].parent != run.sc.SpanID() {
			t.Errorf("model span %d has the wrong parent", i)
		}
	}
	if c := chats[0]; c.attr("gen_ai.usage.input_tokens") != "110" || c.attr("gen_ai.usage.output_tokens") != "20" ||
		c.attr("iq360.cost_micro_usd") != "42" || c.attr("gen_ai.response.id") != "msg_1" {
		t.Errorf("model span: %s", c.dump())
	}
	if c := chats[1]; c.status != codes.Error || c.desc != "retryable" || c.attr("error.type") != "retryable" {
		t.Errorf("failed model span: %s", c.dump())
	}

	toolErrors := map[string]string{
		"execute_tool lookup": "", "execute_tool boom": rSpanToolFailed, "execute_tool soft": rSpanToolError,
		"execute_tool locked": rSpanPermissionDenied, "execute_tool unknown": rSpanUnknownTool, "execute_tool web_search": "",
	}
	for name, errType := range toolErrors {
		s := rNamed(spans, name)
		if len(s) != 1 {
			t.Fatalf("%s: %d spans", name, len(s))
		}
		if s[0].parent != runs[0].sc.SpanID() || s[0].attr("gen_ai.operation.name") != "execute_tool" || s[0].desc != errType {
			t.Errorf("%s: parent or error wrong: %q %s", name, s[0].desc, s[0].dump())
		}
	}
	inner := rNamed(spans, "chat claude-haiku-5-5")
	if len(inner) != 1 || inner[0].parent != rNamed(spans, "execute_tool lookup")[0].sc.SpanID() {
		t.Errorf("a model call inside a tool must be its child")
	}
	rAssertClean(t, rec, v.user.ID.String(), v.user.Email)
}

func TestRSpansFailuresHaveNoContent(t *testing.T) {
	rec := rRecordSpans(t)
	v := rNewEnv(t)
	for _, c := range []struct {
		kind llm.ErrorKind
		want string
	}{{llm.KindFatal, rErrKindFatal}, {llm.KindRefusal, rErrKindRefusal}, {llm.KindNotConfigured, rErrKindNotConfigured}} {
		fake := llmtest.New().PushError(c.kind, errors.New("400 body: SECRET Chanda Mwansa"))
		e := v.engine(t, fake, rTestBudget)
		id := v.newRun(t)
		if err := e.Execute(context.Background(), v.db, v.tenant, id); err != nil {
			t.Fatal(err)
		}
		runs := rNamed(rec.ofRun(id), "invoke_agent test.run")
		if len(runs) != 1 || runs[0].status != codes.Error || runs[0].desc != c.want || runs[0].attr("iq360.run.status") != string(RunFailed) {
			t.Fatalf("%s: run span: %+v", c.kind, runs)
		}
	}

	// shutdown in the middle of a tool
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tool := &rFakeTool{name: "lookup", call: func(context.Context, ToolContext, json.RawMessage) (ToolResult, error) {
		cancel()
		return ToolResult{}, errors.New("SECRET")
	}}
	e := v.engine(t, llmtest.New().PushResponses(llmtest.ToolUse("toolu_1", "lookup", map[string]any{"q": "SECRET"})), rTestBudget, tool)
	id := v.newRun(t)
	if err := e.Execute(ctx, v.db, v.tenant, id); !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v", err)
	}
	spans := rec.ofRun(id)
	for _, name := range []string{"invoke_agent test.run", "execute_tool lookup"} {
		if s := rNamed(spans, name); len(s) != 1 || s[0].desc != rSpanInterrupted {
			t.Fatalf("%s: %+v", name, s)
		}
	}

	// a run that is already finished makes no span
	before := len(rec.ofRun(id))
	other := v.newRun(t)
	v.db.Model(&models.AgentRun{}).Where("id = ?", other).Update("status", string(RunSucceeded))
	if err := e.Execute(context.Background(), v.db, v.tenant, other); err != nil || len(rec.ofRun(other)) != 0 || len(rec.ofRun(id)) != before {
		t.Fatalf("finished run traced: %v", err)
	}
	rAssertClean(t, rec, v.user.ID.String())
}
