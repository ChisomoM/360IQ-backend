package llm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
)

// ---- local stubs (independent of ledger.go, prices.go, roles.go) ----

type anthropicStubLedger struct {
	mu   sync.Mutex
	recs []CallRecord
}

func (l *anthropicStubLedger) Record(_ context.Context, rec CallRecord) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.recs = append(l.recs, rec)
}

func (l *anthropicStubLedger) all() []CallRecord {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]CallRecord(nil), l.recs...)
}

type anthropicStubPrices struct {
	model string
	usage Usage
}

func (p *anthropicStubPrices) Cost(model string, u Usage, _ time.Time) int64 {
	p.model = model
	p.usage = u
	return 4242
}

type anthropicStubModels map[ModelRole]string

func (m anthropicStubModels) Model(r ModelRole) string { return m[r] }

// ---- fake API server ----

type capturedRequest struct {
	Path   string
	Header http.Header
	Body   map[string]any
	Raw    string
}

type fakeAPI struct {
	t      *testing.T
	mu     sync.Mutex
	hits   int
	last   capturedRequest
	status int
	file   string
	sse    bool
}

func newFakeAPI(t *testing.T, status int, file string) (*fakeAPI, *httptest.Server) {
	t.Helper()
	f := &fakeAPI{t: t, status: status, file: file}
	srv := httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(srv.Close)
	return f, srv
}

func (f *fakeAPI) serve(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.hits++
	f.last = capturedRequest{Path: r.URL.Path, Header: r.Header.Clone(), Raw: string(raw)}
	if strings.Contains(r.Header.Get("Content-Type"), "application/json") {
		var body map[string]any
		if err := json.Unmarshal(raw, &body); err != nil {
			f.t.Errorf("request body is not JSON: %v", err)
		}
		f.last.Body = body
	}
	status, file, sse := f.status, f.file, f.sse
	f.mu.Unlock()

	data, err := os.ReadFile(filepath.Join("testdata", "anthropic", file))
	if err != nil {
		f.t.Errorf("read testdata: %v", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if sse {
		w.Header().Set("Content-Type", "text/event-stream")
	} else {
		w.Header().Set("Content-Type", "application/json")
	}
	w.Header().Set("request-id", "req_test")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}

func (f *fakeAPI) hitCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.hits
}

func (f *fakeAPI) request() capturedRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.last
}

func newTestAnthropic(baseURL string, ledger Ledger, prices PriceTable) *Anthropic {
	return NewAnthropic(AnthropicConfig{
		APIKey:     "test-key",
		BaseURL:    baseURL,
		Timeout:    5 * time.Second,
		MaxRetries: 0,
	}, ledger, prices, anthropicStubModels{RoleLoop: "claude-sonnet-5-5", RoleClassify: "claude-haiku-5-5"})
}

func userText(s string) []anthropic.BetaMessageParam {
	return []anthropic.BetaMessageParam{anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(s))}
}

// ---- tests ----

func TestAnthropicPlainTextTurn(t *testing.T) {
	api, srv := newFakeAPI(t, 200, "text.json")
	ledger := &anthropicStubLedger{}
	prices := &anthropicStubPrices{}
	a := newTestAnthropic(srv.URL, ledger, prices)

	resp, err := a.Turn(context.Background(), TurnRequest{
		Meta:      CallMeta{TenantID: "t1", Feature: "test.plain"},
		Role:      RoleLoop,
		System:    []anthropic.BetaTextBlockParam{{Text: "You are terse."}},
		Messages:  userText("hi"),
		MaxTokens: 1024,
	})
	if err != nil {
		t.Fatalf("Turn: %v", err)
	}
	if got := resp.Message.Content[1].Text; got != "Hello from the stub." {
		t.Errorf("text = %q", got)
	}
	if resp.Model != "claude-sonnet-5-5" || resp.FellBack {
		t.Errorf("model = %q fellBack = %v", resp.Model, resp.FellBack)
	}

	req := api.request()
	if req.Path != "/v1/messages" {
		t.Errorf("path = %q", req.Path)
	}
	if req.Body["model"] != "claude-sonnet-5-5" {
		t.Errorf("model in body = %v", req.Body["model"])
	}
	for _, k := range []string{"thinking", "temperature", "top_p", "top_k", "tool_choice", "tools", "fallbacks", "output_config"} {
		if _, ok := req.Body[k]; ok {
			t.Errorf("body unexpectedly has %q", k)
		}
	}

	// Thinking blocks must survive the round trip.
	param := resp.Message.ToParam()
	if param.OfAssistant == nil || param.OfAssistant.Content[0].OfThinking == nil {
		t.Fatalf("thinking block lost in ToParam")
	}
	if sig := param.OfAssistant.Content[0].OfThinking.Signature; sig != "sig_abc" {
		t.Errorf("signature = %q", sig)
	}
}

func TestAnthropicUsageCostAndLedger(t *testing.T) {
	_, srv := newFakeAPI(t, 200, "text.json")
	ledger := &anthropicStubLedger{}
	prices := &anthropicStubPrices{}
	a := newTestAnthropic(srv.URL, ledger, prices)

	meta := CallMeta{TenantID: "t1", Feature: "test.usage"}
	resp, err := a.Turn(context.Background(), TurnRequest{Meta: meta, Role: RoleLoop, Messages: userText("hi"), MaxTokens: 512})
	if err != nil {
		t.Fatalf("Turn: %v", err)
	}
	want := Usage{InputTokens: 120, OutputTokens: 45, CacheReadTokens: 300, CacheWriteTokens: 80, WebSearches: 2, WebFetches: 1, CostMicroUSD: 4242}
	if resp.Usage != want {
		t.Errorf("usage = %+v, want %+v", resp.Usage, want)
	}
	if prices.model != "claude-sonnet-5-5" {
		t.Errorf("priced model = %q", prices.model)
	}

	recs := ledger.all()
	if len(recs) != 1 {
		t.Fatalf("ledger rows = %d, want 1", len(recs))
	}
	r := recs[0]
	if r.Meta.Feature != "test.usage" || r.Model != "claude-sonnet-5-5" || r.ErrorKind != KindNone || r.Usage != want {
		t.Errorf("ledger row = %+v", r)
	}
	if r.Duration <= 0 || r.At.IsZero() {
		t.Errorf("ledger timing missing: %+v", r)
	}
}

func TestAnthropicToolUseTurn(t *testing.T) {
	api, srv := newFakeAPI(t, 200, "tool_use.json")
	a := newTestAnthropic(srv.URL, nil, nil)

	tool := anthropic.BetaToolUnionParam{OfTool: &anthropic.BetaToolParam{
		Name:        "lookup",
		Description: anthropic.String("Look up a company"),
		InputSchema: anthropic.BetaToolInputSchemaParam{
			Properties: map[string]any{"query": map[string]any{"type": "string"}},
			Required:   []string{"query"},
		},
		Strict: anthropic.Bool(true),
	}}
	resp, err := a.Turn(context.Background(), TurnRequest{
		Role:        RoleLoop,
		Model:       "claude-opus-5-5",
		Messages:    userText("find acme"),
		Tools:       []anthropic.BetaToolUnionParam{tool},
		MaxTokens:   2048,
		CacheSystem: true,
	})
	if err != nil {
		t.Fatalf("Turn: %v", err)
	}
	if resp.Message.StopReason != anthropic.BetaStopReasonToolUse {
		t.Errorf("stop reason = %q", resp.Message.StopReason)
	}
	tu := resp.Message.Content[1].AsToolUse()
	if tu.Name != "lookup" || tu.ID != "toolu_1" {
		t.Errorf("tool use = %+v", tu)
	}

	body := api.request().Body
	if body["model"] != "claude-opus-5-5" {
		t.Errorf("explicit model not used: %v", body["model"])
	}
	tc, _ := body["tool_choice"].(map[string]any)
	if tc["type"] != "auto" {
		t.Errorf("tool_choice = %v", body["tool_choice"])
	}
	tools, _ := body["tools"].([]any)
	if len(tools) != 1 {
		t.Fatalf("tools = %v", body["tools"])
	}
	// No system blocks, so the cache breakpoint lands on the last tool.
	if _, ok := tools[0].(map[string]any)["cache_control"]; !ok {
		t.Errorf("cache_control missing on last tool")
	}
	if tool.OfTool.CacheControl.Type != "" {
		t.Errorf("caller tool was mutated")
	}
}

func TestAnthropicRequestParams(t *testing.T) {
	api, srv := newFakeAPI(t, 200, "text.json")
	a := newTestAnthropic(srv.URL, nil, nil)

	system := []anthropic.BetaTextBlockParam{{Text: "a"}, {Text: "b"}}
	_, err := a.Turn(context.Background(), TurnRequest{
		Role:     RoleLoop,
		System:   system,
		Messages: userText("research"),
		Server: &ServerTools{
			MaxSearches:    3,
			MaxFetches:     2,
			AllowedDomains: []string{"example.com"},
		},
		MaxTokens:       4096,
		Effort:          "low",
		OutputSchema:    map[string]any{"type": "object", "properties": map[string]any{"x": map[string]any{"type": "string"}}, "required": []string{"x"}, "additionalProperties": false},
		RefusalFallback: true,
		CacheSystem:     true,
	})
	if err != nil {
		t.Fatalf("Turn: %v", err)
	}
	req := api.request()
	body := req.Body

	tools, _ := body["tools"].([]any)
	if len(tools) != 2 {
		t.Fatalf("tools = %v", body["tools"])
	}
	search := tools[0].(map[string]any)
	fetch := tools[1].(map[string]any)
	if search["type"] != "web_search_20260209" || search["name"] != "web_search" || search["max_uses"] != float64(3) {
		t.Errorf("web search tool = %v", search)
	}
	if fetch["type"] != "web_fetch_20260209" || fetch["name"] != "web_fetch" || fetch["max_uses"] != float64(2) {
		t.Errorf("web fetch tool = %v", fetch)
	}
	if d, _ := search["allowed_domains"].([]any); len(d) != 1 || d[0] != "example.com" {
		t.Errorf("allowed_domains = %v", search["allowed_domains"])
	}
	if _, ok := search["blocked_domains"]; ok {
		t.Errorf("blocked_domains should be absent")
	}

	oc, _ := body["output_config"].(map[string]any)
	if oc["effort"] != "low" {
		t.Errorf("effort = %v", oc["effort"])
	}
	format, _ := oc["format"].(map[string]any)
	if format["type"] != "json_schema" || format["schema"] == nil {
		t.Errorf("format = %v", oc["format"])
	}

	if body["fallbacks"] != "default" {
		t.Errorf("fallbacks = %v", body["fallbacks"])
	}
	if !strings.Contains(req.Header.Get("anthropic-beta"), "server-side-fallback-2026-07-01") {
		t.Errorf("anthropic-beta = %q", req.Header.Get("anthropic-beta"))
	}

	sys, _ := body["system"].([]any)
	if len(sys) != 2 {
		t.Fatalf("system = %v", body["system"])
	}
	if _, ok := sys[0].(map[string]any)["cache_control"]; ok {
		t.Errorf("cache_control on first system block")
	}
	if _, ok := sys[1].(map[string]any)["cache_control"]; !ok {
		t.Errorf("cache_control missing on last system block")
	}
	if system[1].CacheControl.Type != "" {
		t.Errorf("caller system slice was mutated")
	}

	for _, k := range []string{"thinking", "temperature", "top_p", "top_k"} {
		if _, ok := body[k]; ok {
			t.Errorf("body unexpectedly has %q", k)
		}
	}
}

func TestAnthropicRateLimitRetryable(t *testing.T) {
	api, srv := newFakeAPI(t, 429, "error_429.json")
	ledger := &anthropicStubLedger{}
	a := newTestAnthropic(srv.URL, ledger, nil)

	_, err := a.Turn(context.Background(), TurnRequest{Role: RoleLoop, Messages: userText("hi"), MaxTokens: 100})
	if KindOf(err) != KindRetryable {
		t.Fatalf("kind = %q, err = %v", KindOf(err), err)
	}
	if strings.Contains(err.Error(), "SECRET_RESPONSE_TEXT") {
		t.Errorf("error leaks response body: %v", err)
	}
	var ae *anthropic.Error
	if !errors.As(err, &ae) || ae.StatusCode != 429 {
		t.Errorf("underlying *anthropic.Error not reachable")
	}
	if api.hitCount() != 1 {
		t.Errorf("hits = %d, want 1 (MaxRetries 0)", api.hitCount())
	}
	recs := ledger.all()
	if len(recs) != 1 || recs[0].ErrorKind != KindRetryable {
		t.Errorf("ledger = %+v", recs)
	}
}

func TestAnthropicBadRequestFatal(t *testing.T) {
	_, srv := newFakeAPI(t, 400, "error_400.json")
	ledger := &anthropicStubLedger{}
	a := newTestAnthropic(srv.URL, ledger, nil)

	_, err := a.Turn(context.Background(), TurnRequest{Role: RoleLoop, Messages: userText("hi"), MaxTokens: 100})
	if KindOf(err) != KindFatal {
		t.Fatalf("kind = %q, err = %v", KindOf(err), err)
	}
	if strings.Contains(err.Error(), "SECRET_RESPONSE_TEXT") {
		t.Errorf("error leaks response body: %v", err)
	}
	if recs := ledger.all(); len(recs) != 1 || recs[0].ErrorKind != KindFatal {
		t.Errorf("ledger = %+v", recs)
	}
}

func TestAnthropicRefusal(t *testing.T) {
	_, srv := newFakeAPI(t, 200, "refusal.json")
	ledger := &anthropicStubLedger{}
	a := newTestAnthropic(srv.URL, ledger, nil)

	resp, err := a.Turn(context.Background(), TurnRequest{Role: RoleLoop, Messages: userText("hi"), MaxTokens: 100})
	if KindOf(err) != KindRefusal {
		t.Fatalf("kind = %q, err = %v", KindOf(err), err)
	}
	if resp == nil || resp.Message == nil || resp.Message.StopReason != anthropic.BetaStopReasonRefusal {
		t.Fatalf("refusal must still return the message")
	}
	if resp.Usage.InputTokens != 30 {
		t.Errorf("usage = %+v", resp.Usage)
	}
	if recs := ledger.all(); len(recs) != 1 || recs[0].ErrorKind != KindRefusal || recs[0].Usage.InputTokens != 30 {
		t.Errorf("ledger = %+v", recs)
	}
}

func TestAnthropicFallbackServed(t *testing.T) {
	_, srv := newFakeAPI(t, 200, "fallback.json")
	ledger := &anthropicStubLedger{}
	a := newTestAnthropic(srv.URL, ledger, nil)

	resp, err := a.Turn(context.Background(), TurnRequest{Role: RoleLoop, Messages: userText("hi"), MaxTokens: 100, RefusalFallback: true})
	if err != nil {
		t.Fatalf("Turn: %v", err)
	}
	if !resp.FellBack || resp.Model != "claude-sonnet-5" {
		t.Errorf("model = %q fellBack = %v", resp.Model, resp.FellBack)
	}
	if recs := ledger.all(); len(recs) != 1 || !recs[0].FellBack || recs[0].Model != "claude-sonnet-5" {
		t.Errorf("ledger = %+v", recs)
	}
}

func TestAnthropicStreamingForLargeMaxTokens(t *testing.T) {
	api, srv := newFakeAPI(t, 200, "stream.sse")
	api.sse = true
	a := newTestAnthropic(srv.URL, nil, nil)

	resp, err := a.Turn(context.Background(), TurnRequest{Role: RoleLoop, Messages: userText("long"), MaxTokens: 64000})
	if err != nil {
		t.Fatalf("Turn: %v", err)
	}
	if got := resp.Message.Content[0].Text; got != "Streamed reply." {
		t.Errorf("text = %q", got)
	}
	if resp.Usage.InputTokens != 200 || resp.Usage.OutputTokens != 900 {
		t.Errorf("usage = %+v", resp.Usage)
	}
	if api.request().Body["stream"] != true {
		t.Errorf("expected stream: true in request body")
	}
}

func TestAnthropicOutputSchemaWithCitationsRejected(t *testing.T) {
	api, srv := newFakeAPI(t, 200, "text.json")
	ledger := &anthropicStubLedger{}
	a := newTestAnthropic(srv.URL, ledger, nil)

	doc := anthropic.BetaContentBlockParamUnion{OfDocument: &anthropic.BetaRequestDocumentBlockParam{
		Source:    anthropic.BetaRequestDocumentBlockSourceUnionParam{OfText: &anthropic.BetaPlainTextSourceParam{Data: "doc"}},
		Citations: anthropic.BetaCitationsConfigParam{Enabled: anthropic.Bool(true)},
	}}
	_, err := a.Turn(context.Background(), TurnRequest{
		Role:         RoleLoop,
		Messages:     []anthropic.BetaMessageParam{anthropic.NewBetaUserMessage(doc, anthropic.NewBetaTextBlock("summarize"))},
		MaxTokens:    100,
		OutputSchema: map[string]any{"type": "object"},
	})
	if KindOf(err) != KindFatal {
		t.Fatalf("kind = %q, err = %v", KindOf(err), err)
	}
	if api.hitCount() != 0 {
		t.Errorf("HTTP call made: %d", api.hitCount())
	}
	if len(ledger.all()) != 1 {
		t.Errorf("ledger rows = %d, want 1", len(ledger.all()))
	}
}

func TestAnthropicHighEffortRejected(t *testing.T) {
	api, srv := newFakeAPI(t, 200, "text.json")
	a := newTestAnthropic(srv.URL, nil, nil)

	_, err := a.Turn(context.Background(), TurnRequest{Role: RoleLoop, Messages: userText("hi"), MaxTokens: 100, Effort: "high"})
	if KindOf(err) != KindFatal {
		t.Fatalf("kind = %q, err = %v", KindOf(err), err)
	}
	if api.hitCount() != 0 {
		t.Errorf("HTTP call made: %d", api.hitCount())
	}
}

func TestAnthropicBothDomainListsRejected(t *testing.T) {
	api, srv := newFakeAPI(t, 200, "text.json")
	a := newTestAnthropic(srv.URL, nil, nil)

	_, err := a.Turn(context.Background(), TurnRequest{
		Role: RoleLoop, Messages: userText("hi"), MaxTokens: 100,
		Server: &ServerTools{MaxSearches: 1, AllowedDomains: []string{"a.com"}, BlockedDomains: []string{"b.com"}},
	})
	if KindOf(err) != KindFatal {
		t.Fatalf("kind = %q, err = %v", KindOf(err), err)
	}
	if api.hitCount() != 0 {
		t.Errorf("HTTP call made: %d", api.hitCount())
	}
}

func TestAnthropicMissingKeyNotConfigured(t *testing.T) {
	api, srv := newFakeAPI(t, 200, "text.json")
	ledger := &anthropicStubLedger{}
	a := NewAnthropic(AnthropicConfig{BaseURL: srv.URL}, ledger, nil, anthropicStubModels{RoleLoop: "claude-sonnet-5-5"})

	if a.Configured() {
		t.Fatalf("Configured() = true without a key")
	}
	_, err := a.Turn(context.Background(), TurnRequest{Role: RoleLoop, Messages: userText("hi"), MaxTokens: 100})
	if KindOf(err) != KindNotConfigured {
		t.Fatalf("kind = %q, err = %v", KindOf(err), err)
	}
	_, err = a.UploadFile(context.Background(), FileUpload{Name: "a.pdf", MIME: "application/pdf", Data: []byte("abc")})
	if KindOf(err) != KindNotConfigured {
		t.Fatalf("upload kind = %q, err = %v", KindOf(err), err)
	}
	if api.hitCount() != 0 {
		t.Errorf("HTTP call made: %d", api.hitCount())
	}
	if len(ledger.all()) != 2 {
		t.Errorf("ledger rows = %d, want 2", len(ledger.all()))
	}
}

func TestAnthropicCancelledContext(t *testing.T) {
	_, srv := newFakeAPI(t, 200, "text.json")
	a := newTestAnthropic(srv.URL, nil, nil)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := a.Turn(ctx, TurnRequest{Role: RoleLoop, Messages: userText("hi"), MaxTokens: 100})
	if KindOf(err) != KindCancelled {
		t.Fatalf("kind = %q, err = %v", KindOf(err), err)
	}
}

func TestAnthropicUploadFile(t *testing.T) {
	api, srv := newFakeAPI(t, 200, "file.json")
	ledger := &anthropicStubLedger{}
	a := newTestAnthropic(srv.URL, ledger, nil)

	id, err := a.UploadFile(context.Background(), FileUpload{
		Meta: CallMeta{TenantID: "t1", Feature: "documents.upload"},
		Name: "report.pdf", MIME: "application/pdf", Data: []byte("pdf"),
	})
	if err != nil {
		t.Fatalf("UploadFile: %v", err)
	}
	if id != "file_abc123" {
		t.Errorf("id = %q", id)
	}
	req := api.request()
	if req.Path != "/v1/files" {
		t.Errorf("path = %q", req.Path)
	}
	if strings.Contains(req.Header.Get("anthropic-beta"), "files-api") {
		t.Errorf("Files API is GA; no beta header expected")
	}
	if !strings.Contains(req.Raw, `filename="report.pdf"`) {
		t.Errorf("multipart filename missing")
	}
	recs := ledger.all()
	if len(recs) != 1 || recs[0].Meta.Feature != "documents.upload" || recs[0].Usage != (Usage{}) || recs[0].ErrorKind != KindNone {
		t.Errorf("ledger = %+v", recs)
	}
}
