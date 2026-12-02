package llm

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// streamThreshold is the MaxTokens above which Turn uses the streaming
// endpoint, so long generations do not run into HTTP timeouts.
const streamThreshold = 16000

// AnthropicConfig configures the Claude adapter.
type AnthropicConfig struct {
	APIKey  string
	BaseURL string // optional; empty uses the SDK default (tests point it at httptest)
	// Timeout bounds one non-streaming HTTP attempt. Zero keeps the SDK default.
	// Streaming calls are bounded only by the caller's context.
	Timeout time.Duration
	// MaxRetries is passed to the SDK as is: 0 means no SDK retries.
	MaxRetries int
}

// Anthropic implements Client on the Claude API (Beta Messages surface).
type Anthropic struct {
	cfg    AnthropicConfig
	client anthropic.Client
	ledger Ledger
	prices PriceTable
	models ModelResolver
}

var _ Client = (*Anthropic)(nil)

// NewAnthropic builds the adapter. ledger and prices may be nil. models may be
// nil when every request names its Model explicitly.
func NewAnthropic(cfg AnthropicConfig, ledger Ledger, prices PriceTable, models ModelResolver) *Anthropic {
	a := &Anthropic{cfg: cfg, ledger: ledger, prices: prices, models: models}
	if cfg.APIKey != "" {
		opts := []option.RequestOption{
			option.WithAPIKey(cfg.APIKey),
			option.WithMaxRetries(max(cfg.MaxRetries, 0)),
		}
		if cfg.BaseURL != "" {
			opts = append(opts, option.WithBaseURL(cfg.BaseURL))
		}
		a.client = anthropic.NewClient(opts...)
	}
	return a
}

// Configured reports whether an API key is present.
func (a *Anthropic) Configured() bool { return a.cfg.APIKey != "" }

// Turn sends one model turn. It records exactly one ledger row.
func (a *Anthropic) Turn(ctx context.Context, req TurnRequest) (*TurnResponse, error) {
	start := time.Now()
	model := a.resolveModel(req)
	req.Meta = ScopeMeta(ctx, req.Meta)

	resp, err := a.turn(ctx, req, model)

	rec := CallRecord{
		Meta:      req.Meta,
		Model:     model,
		ErrorKind: KindOf(err),
		Duration:  time.Since(start),
		At:        start,
	}
	if resp != nil {
		resp.Duration = rec.Duration
		rec.Model = resp.Model
		rec.FellBack = resp.FellBack
		rec.Usage = resp.Usage
		ScopeAdd(ctx, resp.Usage)
	}
	a.record(ctx, rec)
	return resp, err
}

func (a *Anthropic) turn(ctx context.Context, req TurnRequest, model string) (*TurnResponse, error) {
	if !a.Configured() {
		return nil, &Error{Kind: KindNotConfigured, Err: errors.New("anthropic: no API key")}
	}
	if model == "" {
		return nil, &Error{Kind: KindFatal, Err: fmt.Errorf("anthropic: no model for role %q", req.Role)}
	}
	params, err := buildParams(req, model)
	if err != nil {
		return nil, err
	}

	var msg *anthropic.BetaMessage
	if req.MaxTokens > streamThreshold {
		msg, err = a.stream(ctx, params)
	} else {
		var opts []option.RequestOption
		if a.cfg.Timeout > 0 {
			opts = append(opts, option.WithRequestTimeout(a.cfg.Timeout))
		}
		msg, err = a.client.Beta.Messages.New(ctx, params, opts...)
	}
	if err != nil {
		return nil, classify(ctx, err)
	}

	resp := &TurnResponse{Message: msg, Model: model}
	resp.Model, resp.FellBack = servedModel(msg, model)
	resp.Usage = usageOf(msg.Usage)
	if a.prices != nil {
		resp.Usage.CostMicroUSD = a.prices.Cost(resp.Model, resp.Usage, time.Now())
	}
	if msg.StopReason == anthropic.BetaStopReasonRefusal {
		return resp, &Error{Kind: KindRefusal, Err: fmt.Errorf("anthropic: refusal (category %q)", string(msg.StopDetails.Category))}
	}
	return resp, nil
}

func (a *Anthropic) stream(ctx context.Context, params anthropic.BetaMessageNewParams) (*anthropic.BetaMessage, error) {
	s := a.client.Beta.Messages.NewStreaming(ctx, params)
	defer s.Close()
	msg := anthropic.BetaMessage{}
	for s.Next() {
		if err := msg.Accumulate(s.Current()); err != nil {
			return nil, err
		}
	}
	if err := s.Err(); err != nil {
		return nil, err
	}
	return &msg, nil
}

// UploadFile stores a file with the Files API (GA) and returns its id.
func (a *Anthropic) UploadFile(ctx context.Context, f FileUpload) (string, error) {
	start := time.Now()
	id, err := a.upload(ctx, f)
	a.record(ctx, CallRecord{
		Meta:      ScopeMeta(ctx, f.Meta),
		ErrorKind: KindOf(err),
		Duration:  time.Since(start),
		At:        start,
	})
	return id, err
}

func (a *Anthropic) upload(ctx context.Context, f FileUpload) (string, error) {
	if !a.Configured() {
		return "", &Error{Kind: KindNotConfigured, Err: errors.New("anthropic: no API key")}
	}
	var opts []option.RequestOption
	if a.cfg.Timeout > 0 {
		opts = append(opts, option.WithRequestTimeout(a.cfg.Timeout))
	}
	meta, err := a.client.Files.Upload(ctx, anthropic.FileUploadParams{
		File: anthropic.File(bytes.NewReader(f.Data), f.Name, f.MIME),
	}, opts...)
	if err != nil {
		return "", classify(ctx, err)
	}
	return meta.ID, nil
}

func (a *Anthropic) record(ctx context.Context, rec CallRecord) {
	if a.ledger == nil {
		return
	}
	// The ledger row must be written even when the caller's context is done.
	a.ledger.Record(context.WithoutCancel(ctx), rec)
}

func (a *Anthropic) resolveModel(req TurnRequest) string {
	if req.Model != "" {
		return req.Model
	}
	if a.models != nil {
		return a.models.Model(req.Role)
	}
	return ""
}

// maxFetchContentTokens caps how much of one fetched page enters the context,
// so a very large page cannot use up a run's budget. The API applies it
// approximately, and not to binary content such as PDFs.
const maxFetchContentTokens = 30_000

// buildParams maps a TurnRequest to Beta Messages params. It validates the
// request and returns a fatal *Error for combinations the API rejects.
func buildParams(req TurnRequest, model string) (anthropic.BetaMessageNewParams, error) {
	p := anthropic.BetaMessageNewParams{
		Model:     anthropic.Model(model),
		MaxTokens: req.MaxTokens,
		Messages:  req.Messages,
	}

	switch req.Effort {
	case "":
	case "low", "medium":
		p.OutputConfig.Effort = anthropic.BetaOutputConfigEffort(req.Effort)
	default:
		return p, fatalf("anthropic: effort %q not allowed", req.Effort)
	}

	if req.OutputSchema != nil {
		if hasCitedDocument(req.Messages) {
			return p, fatalf("anthropic: OutputSchema cannot be combined with citation-enabled documents")
		}
		p.OutputConfig.Format = anthropic.BetaJSONOutputFormatParam{Schema: req.OutputSchema}
	}

	tools := make([]anthropic.BetaToolUnionParam, 0, len(req.Tools)+2)
	tools = append(tools, req.Tools...)
	if s := req.Server; s != nil {
		if len(s.AllowedDomains) > 0 && (len(s.BlockedDomains) > 0 || len(s.FetchBlockedDomains) > 0) {
			return p, fatalf("anthropic: allowed and blocked domains are mutually exclusive")
		}
		if s.MaxSearches > 0 {
			tools = append(tools, anthropic.BetaToolUnionParam{OfWebSearchTool20260209: &anthropic.BetaWebSearchTool20260209Param{
				MaxUses:        anthropic.Int(s.MaxSearches),
				AllowedDomains: s.AllowedDomains,
				BlockedDomains: s.BlockedDomains,
			}})
		}
		if s.MaxFetches > 0 {
			blocked := s.BlockedDomains
			if len(s.FetchBlockedDomains) > 0 {
				blocked = s.FetchBlockedDomains
			}
			fetch := &anthropic.BetaWebFetchTool20260209Param{
				MaxUses:          anthropic.Int(s.MaxFetches),
				MaxContentTokens: anthropic.Int(maxFetchContentTokens),
				AllowedDomains:   s.AllowedDomains,
				BlockedDomains:   blocked,
			}
			// the API rejects citations together with an output schema
			if req.OutputSchema == nil {
				fetch.Citations = anthropic.BetaCitationsConfigParam{Enabled: anthropic.Bool(true)}
			}
			tools = append(tools, anthropic.BetaToolUnionParam{OfWebFetchTool20260209: fetch})
		}
	}

	system := req.System
	if req.CacheSystem {
		// Render order is tools, then system, so a breakpoint on the last system
		// block caches both. Copy before editing so caller slices stay untouched.
		if len(system) > 0 {
			system = append([]anthropic.BetaTextBlockParam(nil), system...)
			system[len(system)-1].CacheControl = anthropic.NewBetaCacheControlEphemeralParam()
		} else if len(tools) > 0 {
			tools = withCacheOnLastTool(tools)
		}
	}
	p.System = system
	if req.CacheMessages {
		// automatic caching: the API places a breakpoint on the last block, so
		// the next turn of a long run reads the earlier conversation from cache
		p.CacheControl = anthropic.NewBetaCacheControlEphemeralParam()
	}

	if len(tools) > 0 {
		p.Tools = tools
		p.ToolChoice = anthropic.BetaToolChoiceUnionParam{OfAuto: &anthropic.BetaToolChoiceAutoParam{}}
	}

	if req.RefusalFallback {
		p.Betas = append(p.Betas, anthropic.AnthropicBetaServerSideFallback2026_07_01)
		p.Fallbacks = anthropic.BetaFallbacksParamOfDefault()
	}
	return p, nil
}

// withCacheOnLastTool sets a cache breakpoint on a copy of the last tool when
// it is a client tool or one of the web tools this adapter builds.
func withCacheOnLastTool(tools []anthropic.BetaToolUnionParam) []anthropic.BetaToolUnionParam {
	last := tools[len(tools)-1]
	switch {
	case last.OfTool != nil:
		t := *last.OfTool
		t.CacheControl = anthropic.NewBetaCacheControlEphemeralParam()
		tools[len(tools)-1] = anthropic.BetaToolUnionParam{OfTool: &t}
	case last.OfWebSearchTool20260209 != nil:
		t := *last.OfWebSearchTool20260209
		t.CacheControl = anthropic.NewBetaCacheControlEphemeralParam()
		tools[len(tools)-1] = anthropic.BetaToolUnionParam{OfWebSearchTool20260209: &t}
	case last.OfWebFetchTool20260209 != nil:
		t := *last.OfWebFetchTool20260209
		t.CacheControl = anthropic.NewBetaCacheControlEphemeralParam()
		tools[len(tools)-1] = anthropic.BetaToolUnionParam{OfWebFetchTool20260209: &t}
	}
	return tools
}

// hasCitedDocument reports whether any message carries a document block with
// citations enabled, at the top level or inside a tool result.
func hasCitedDocument(msgs []anthropic.BetaMessageParam) bool {
	for _, m := range msgs {
		var blocks []anthropic.BetaContentBlockParamUnion
		switch {
		case m.OfUser != nil:
			blocks = m.OfUser.Content
		case m.OfAssistant != nil:
			blocks = m.OfAssistant.Content
		}
		for _, b := range blocks {
			if d := b.OfDocument; d != nil && citationsOn(d.Citations) {
				return true
			}
			if tr := b.OfToolResult; tr != nil {
				for _, c := range tr.Content {
					if d := c.OfDocument; d != nil && citationsOn(d.Citations) {
						return true
					}
				}
			}
		}
	}
	return false
}

func citationsOn(c anthropic.BetaCitationsConfigParam) bool {
	return c.Enabled.Valid() && c.Enabled.Value
}

// servedModel reports the model that produced the final content and whether a
// refusal fallback served it. A fallback-served turn carries a fallback_message
// entry in usage.iterations and a fallback content block naming the new model.
func servedModel(msg *anthropic.BetaMessage, requested string) (string, bool) {
	served := string(msg.Model)
	if served == "" {
		served = requested
	}
	fellBack := false
	for _, it := range msg.Usage.Iterations {
		if it.Type == "fallback_message" {
			fellBack = true
			if m := string(it.AsFallbackMessage().Model); m != "" {
				served = m
			}
		}
	}
	for _, b := range msg.Content {
		if b.Type == "fallback" {
			fellBack = true
			if m := string(b.AsFallback().To.Model); m != "" {
				served = m
			}
		}
	}
	return served, fellBack
}

func usageOf(u anthropic.BetaUsage) Usage {
	return Usage{
		InputTokens:      u.InputTokens,
		OutputTokens:     u.OutputTokens,
		CacheReadTokens:  u.CacheReadInputTokens,
		CacheWriteTokens: u.CacheCreationInputTokens,
		WebSearches:      u.ServerToolUse.WebSearchRequests,
		WebFetches:       u.ServerToolUse.WebFetchRequests,
	}
}

func fatalf(format string, args ...any) *Error {
	return &Error{Kind: KindFatal, Err: fmt.Errorf(format, args...)}
}

// apiError is the content-free form of an SDK API error. The SDK's own Error()
// appends the raw response body, which this package never surfaces.
type apiError struct {
	status    int
	errType   string
	requestID string
	cause     error
}

func (e *apiError) Error() string {
	return fmt.Sprintf("anthropic: status %d type %q request_id %q", e.status, e.errType, e.requestID)
}

func (e *apiError) Unwrap() error { return e.cause }

// classify maps an SDK or transport error to an *Error.
func classify(ctx context.Context, err error) error {
	if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
		return &Error{Kind: KindCancelled, Err: context.Canceled}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return &Error{Kind: KindRetryable, Err: context.DeadlineExceeded}
	}

	var ae *anthropic.Error
	if errors.As(err, &ae) {
		clean := &apiError{status: ae.StatusCode, errType: string(ae.Type()), requestID: ae.RequestID, cause: ae}
		return &Error{Kind: kindForStatus(ae.StatusCode, clean.errType), Err: clean}
	}

	var ne net.Error
	if errors.As(err, &ne) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
		return &Error{Kind: KindRetryable, Err: fmt.Errorf("anthropic: network: %w", err)}
	}
	return &Error{Kind: KindFatal, Err: fmt.Errorf("anthropic: %w", err)}
}

func kindForStatus(status int, errType string) ErrorKind {
	switch {
	case status == 408, status == 409, status == 429, status >= 500:
		return KindRetryable
	case status >= 400:
		return KindFatal
	}
	// An error event inside a 200 stream carries only its type.
	switch errType {
	case "overloaded_error", "api_error", "rate_limit_error", "timeout_error":
		return KindRetryable
	}
	return KindFatal
}
