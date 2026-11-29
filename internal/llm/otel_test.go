package llm_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"backend/internal/llm"
	"backend/internal/llm/llmtest"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/google/uuid"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/embedded"
	"go.opentelemetry.io/otel/trace/noop"
)

// recorder is a minimal recording TracerProvider, Tracer and (through
// recSpan) Span. The test is single threaded.
type recorder struct {
	embedded.TracerProvider
	spans []*recSpan
}

func (r *recorder) Tracer(string, ...trace.TracerOption) trace.Tracer { return &recTracer{r: r} }

type recTracer struct {
	embedded.Tracer
	r *recorder
}

func (t *recTracer) Start(ctx context.Context, name string, opts ...trace.SpanStartOption) (context.Context, trace.Span) {
	cfg := trace.NewSpanStartConfig(opts...)
	s := &recSpan{r: t.r, name: name, kind: cfg.SpanKind(), attrs: map[attribute.Key]attribute.Value{}}
	s.SetAttributes(cfg.Attributes()...)
	t.r.spans = append(t.r.spans, s)
	return trace.ContextWithSpan(ctx, s), s
}

type recSpan struct {
	embedded.Span
	r     *recorder
	name  string
	kind  trace.SpanKind
	attrs map[attribute.Key]attribute.Value
	extra []string // events, links, recorded errors: all must stay empty
	code  codes.Code
	desc  string
	ended bool
}

func (s *recSpan) End(...trace.SpanEndOption)           { s.ended = true }
func (s *recSpan) IsRecording() bool                    { return true }
func (s *recSpan) SpanContext() trace.SpanContext       { return trace.SpanContext{} }
func (s *recSpan) TracerProvider() trace.TracerProvider { return s.r }
func (s *recSpan) SetName(n string)                     { s.name = n }
func (s *recSpan) SetStatus(c codes.Code, d string)     { s.code, s.desc = c, d }
func (s *recSpan) AddEvent(n string, _ ...trace.EventOption) {
	s.extra = append(s.extra, n)
}
func (s *recSpan) AddLink(l trace.Link) { s.extra = append(s.extra, fmt.Sprint(l)) }
func (s *recSpan) RecordError(err error, _ ...trace.EventOption) {
	s.extra = append(s.extra, fmt.Sprint(err))
}
func (s *recSpan) SetAttributes(kv ...attribute.KeyValue) {
	for _, a := range kv {
		s.attrs[a.Key] = a.Value
	}
}

func (s *recSpan) attr(k attribute.Key) string { return s.attrs[k].Emit() }

func (s *recSpan) dump() string {
	var b strings.Builder
	b.WriteString(s.name + " " + s.desc + " " + strings.Join(s.extra, " "))
	for k, v := range s.attrs {
		fmt.Fprintf(&b, " | %s=%s", k, v.Emit())
	}
	return b.String()
}

func record(t *testing.T) *recorder {
	t.Helper()
	r := &recorder{}
	otel.SetTracerProvider(r)
	t.Cleanup(func() { otel.SetTracerProvider(noop.NewTracerProvider()) })
	return r
}

func TestTracedSpansCarryNoContent(t *testing.T) {
	rec := record(t)
	const secret = "SECRET Chanda Mwansa chanda@example.com"
	tenant, run, user := uuid.New(), uuid.New(), uuid.New()

	resp := llmtest.WithUsage(llmtest.ToolUse("toolu_1", "lookup", map[string]any{"q": secret}),
		llm.Usage{InputTokens: 10, OutputTokens: 4, CacheReadTokens: 5, CacheWriteTokens: 1, WebSearches: 2, CostMicroUSD: 99})
	fake := llmtest.New().PushResponses(resp).PushError(llm.KindFatal, errors.New("400 body: "+secret))
	fake.PushUpload("", errors.New(secret))
	c := llm.Traced(fake, llm.DefaultRoles())
	if llm.Traced(c, nil) != c {
		t.Fatal("wrapping twice must return the same client")
	}
	if llm.Traced(nil, nil) != nil || !c.Configured() {
		t.Fatal("nil and Configured")
	}

	req := llm.TurnRequest{
		Meta:      llm.CallMeta{TenantID: tenant.String(), UserID: &user, Feature: "research", RunID: &run},
		Role:      llm.RoleClassify,
		System:    []anthropic.BetaTextBlockParam{{Text: secret}},
		Messages:  []anthropic.BetaMessageParam{anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(secret))},
		MaxTokens: 500,
	}
	got, err := c.Turn(context.Background(), req)
	if err != nil || got != resp {
		t.Fatalf("response must pass through: %v", err)
	}
	// free text where identifiers belong is dropped, not recorded
	req.Meta = llm.CallMeta{TenantID: "Mwansa Holdings", Feature: secret}
	req.Model = secret
	if _, err := c.Turn(context.Background(), req); llm.KindOf(err) != llm.KindFatal || !strings.Contains(err.Error(), secret) {
		t.Fatalf("error must pass through unchanged: %v", err)
	}
	if _, err := c.UploadFile(context.Background(), llm.FileUpload{Name: secret + ".pdf", MIME: "application/pdf", Data: []byte(secret)}); err == nil {
		t.Fatal("want the upload error")
	}

	if len(rec.spans) != 3 {
		t.Fatalf("spans: %d", len(rec.spans))
	}
	for _, s := range rec.spans {
		d := s.dump()
		for _, f := range []string{"SECRET", "Mwansa", "@", user.String()} {
			if strings.Contains(d, f) {
				t.Errorf("span holds %q: %s", f, d)
			}
		}
		if !s.ended || len(s.extra) != 0 || s.kind != trace.SpanKindClient {
			t.Errorf("span: ended %v, extra %v, kind %v", s.ended, s.extra, s.kind)
		}
	}

	ok := rec.spans[0]
	for k, want := range map[attribute.Key]string{
		llm.AttrOperation: "chat", llm.AttrProvider: "anthropic", llm.AttrRequestModel: "claude-haiku-5-5",
		llm.AttrResponseModel: llmtest.DefaultModel, llm.AttrInputTokens: "16", llm.AttrOutputTokens: "4",
		llm.AttrCacheRead: "5", llm.AttrCacheCreation: "1", llm.AttrWebSearches: "2", llm.AttrCostMicroUSD: "99",
		llm.AttrFinishReasons: `["tool_use"]`, llm.AttrConversationID: run.String(), llm.AttrTenantID: tenant.String(),
		llm.AttrFeature: "research", llm.AttrMaxTokens: "500",
	} {
		if got := ok.attr(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	if ok.name != "chat claude-haiku-5-5" || ok.code != codes.Unset {
		t.Errorf("name and status: %q %v", ok.name, ok.code)
	}
	if bad := rec.spans[1]; bad.name != "chat" || bad.code != codes.Error || bad.desc != "fatal" || bad.attr(llm.AttrErrorType) != "fatal" {
		t.Errorf("failed span: %s", bad.dump())
	}
	if up := rec.spans[2]; up.name != "upload_file" || up.code != codes.Error || up.attr(llm.AttrUploadBytes) != fmt.Sprint(len(secret)) {
		t.Errorf("upload span: %s", up.dump())
	}
}

// With no TracerProvider set up the wrapper only passes calls on.
func TestTracedWithoutProvider(t *testing.T) {
	otel.SetTracerProvider(noop.NewTracerProvider())
	resp := llmtest.Text("hello")
	got, err := llm.Traced(llmtest.New().PushResponses(resp), nil).Turn(context.Background(), llm.TurnRequest{})
	if err != nil || got != resp {
		t.Fatalf("pass through: %v", err)
	}
}

func TestSpanValue(t *testing.T) {
	for _, ok := range []string{"claude-sonnet-5-5", "documents.summarize", "toolu_01AbC", "a:b/c"} {
		if llm.SpanValue(ok) != ok {
			t.Errorf("%q dropped", ok)
		}
	}
	for _, bad := range []string{"", "two words", "a@b.com", "line\nbreak", `{"a":1}`, strings.Repeat("a", 129)} {
		if llm.SpanValue(bad) != "" {
			t.Errorf("%q kept", bad)
		}
	}
}
