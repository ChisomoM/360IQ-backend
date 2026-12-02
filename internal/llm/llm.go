// Package llm is the Claude provider port. Every model call in 360IQ goes
// through Client so that usage is recorded in one ledger, tests can swap in a
// fake (package llmtest), and the agent runner keeps a control point between
// turns.
//
// The port keeps Anthropic SDK types end to end (the Beta message types,
// because server-side refusal fallbacks are only on the beta surface). It does
// not run a tool loop: one call is one model turn. The loop lives in
// modules/agents.
//
// Ownership (Wave 1): llm.go is the contract and changes only through the lead.
// anthropic*.go belongs to P1. ledger*.go, roles.go, prices.go and migrate.go
// belong to P2. llmtest belongs to P4.
package llm

import (
	"context"
	"errors"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/google/uuid"
)

// ModelRole names what a call is for. Each role maps to a configured model.
type ModelRole string

const (
	RoleLoop     ModelRole = "loop"     // agent tool loops (default claude-sonnet-5-5)
	RoleExtract  ModelRole = "extract"  // structured extraction and proposals (default claude-sonnet-5-5)
	RoleClassify ModelRole = "classify" // cheap filtering and classification (default claude-haiku-5-5)
)

// ModelResolver turns a role into a model id. Implemented in roles.go (P2).
type ModelResolver interface {
	Model(role ModelRole) string
}

// ErrorKind is the stable classification of a failed call.
type ErrorKind string

const (
	KindNone          ErrorKind = ""
	KindRetryable     ErrorKind = "retryable"      // 408, 409, 429, 5xx, overloaded, timeouts, network
	KindRefusal       ErrorKind = "refusal"        // stop_reason refusal with no fallback able to serve it
	KindFatal         ErrorKind = "fatal"          // 400, 401, 403, 404, invalid request
	KindNotConfigured ErrorKind = "not_configured" // no API key
	KindCancelled     ErrorKind = "cancelled"      // context cancelled by the caller
)

// Error wraps a failure with its kind. Messages never contain prompt or
// response content.
type Error struct {
	Kind ErrorKind
	Err  error
}

func (e *Error) Error() string {
	if e.Err == nil {
		return string(e.Kind)
	}
	return string(e.Kind) + ": " + e.Err.Error()
}

func (e *Error) Unwrap() error { return e.Err }

// KindOf returns the kind of err, or KindFatal for an unclassified error.
func KindOf(err error) ErrorKind {
	if err == nil {
		return KindNone
	}
	var e *Error
	if errors.As(err, &e) {
		return e.Kind
	}
	if errors.Is(err, context.Canceled) {
		return KindCancelled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return KindRetryable
	}
	return KindFatal
}

// CallMeta attributes a call for the ledger and controls logging.
type CallMeta struct {
	TenantID  string
	UserID    *uuid.UUID
	Feature   string     // e.g. "documents.summarize", "captures.extract", "research"
	RunID     *uuid.UUID // agent run, when the call belongs to one
	Sensitive bool       // never log request or response content (default for anything with personal data)
}

// ServerTools enables Anthropic server-side web tools for one turn. The caller
// (the runner) sets the Max fields from the remaining budget, so budgets stay
// enforced in code. Zero Max disables that tool.
type ServerTools struct {
	MaxSearches    int64
	MaxFetches     int64
	AllowedDomains []string // either Allowed or Blocked, never both
	BlockedDomains []string
	// FetchBlockedDomains, when set, is the block list of web_fetch instead of
	// BlockedDomains, so a site may show up in search results without ever being
	// fetched.
	FetchBlockedDomains []string
}

// TurnRequest is one model turn.
type TurnRequest struct {
	Meta  CallMeta
	Role  ModelRole
	Model string // optional explicit model; overrides Role (a run pins its model here)

	System    []anthropic.BetaTextBlockParam
	Messages  []anthropic.BetaMessageParam
	Tools     []anthropic.BetaToolUnionParam // client tools, strict schemas; tool_choice is always auto
	Server    *ServerTools
	MaxTokens int64
	Effort    string // "" (model default), "low", "medium"; never "high" unless an eval justifies it

	// OutputSchema requests structured output (output_config.format) with this
	// JSON schema. Must be nil when any message contains a document block with
	// citations enabled (the API rejects the combination).
	OutputSchema map[string]any

	// RefusalFallback turns on server-side refusal fallbacks (fallbacks: "default").
	// Ignored for models that do not support it.
	RefusalFallback bool

	// CacheSystem places a cache breakpoint after the system prompt and tools.
	CacheSystem bool
	// CacheMessages caches the conversation so far (automatic caching). Set it
	// for multi-turn loops.
	CacheMessages bool
}

// TurnResponse is the model's reply to one turn.
type TurnResponse struct {
	Message  *anthropic.BetaMessage
	Model    string // the model that actually served the turn
	FellBack bool   // a refusal fallback model served the turn
	Usage    Usage
	Duration time.Duration
}

// Usage is what one call consumed. CostMicroUSD is computed from the dated
// price table (prices.go).
type Usage struct {
	InputTokens      int64
	OutputTokens     int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	WebSearches      int64
	WebFetches       int64
	CostMicroUSD     int64
}

// FileUpload is a document sent to the Files API once and reused by file_id.
type FileUpload struct {
	Meta CallMeta
	Name string
	MIME string
	Data []byte
}

// Client is the provider port.
type Client interface {
	// Turn sends one request. It records a ledger row whether or not it succeeds.
	Turn(ctx context.Context, req TurnRequest) (*TurnResponse, error)
	// UploadFile stores a file with the Files API and returns its file_id.
	UploadFile(ctx context.Context, f FileUpload) (string, error)
	// Configured reports whether an API key is present.
	Configured() bool
}

// CallRecord is one ledger row.
type CallRecord struct {
	Meta      CallMeta
	Model     string
	FellBack  bool
	Usage     Usage
	ErrorKind ErrorKind
	Duration  time.Duration
	At        time.Time
}

// Ledger stores CallRecords. Implemented in ledger.go (P2). Record must never
// fail the caller's work: implementations log and swallow storage errors.
type Ledger interface {
	Record(ctx context.Context, rec CallRecord)
}

// PriceTable computes the cost of usage for a model. Implemented in prices.go (P2).
type PriceTable interface {
	Cost(model string, u Usage, at time.Time) int64 // micro-USD
}
