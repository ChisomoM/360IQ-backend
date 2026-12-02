// Package agents is the 360IQ agent runtime: definitions, durable runs on
// River, the runner loop with budgets enforced in code, and the tool registry.
//
// Agents only read and propose. No tool writes to profiles, signals or
// documents; writes happen when a person approves a proposal.
//
// Ownership (Wave 2): agents.go is the contract and changes only through the
// lead. queue*.go, worker*.go and migrate.go belong to Q1. runner*.go and
// budget*.go belong to Q2. The tools subpackage belongs to R1 (Wave 3).
// report*.go belongs to R5 (Wave 3).
package agents

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"backend/internal/llm"
	"backend/modules/profiles"
	"backend/modules/proposals"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// RunStatus values stored in models.AgentRun.Status.
type RunStatus string

const (
	RunQueued    RunStatus = "QUEUED"
	RunRunning   RunStatus = "RUNNING"
	RunWaiting   RunStatus = "WAITING" // paused, e.g. provider outage backoff; resumes from the last completed step
	RunSucceeded RunStatus = "SUCCEEDED"
	RunReduced   RunStatus = "REDUCED" // stopped early (budget, partial failure) with usable results
	RunFailed    RunStatus = "FAILED"
	RunCancelled RunStatus = "CANCELLED"
)

// Terminal reports whether a run can no longer change.
func (s RunStatus) Terminal() bool {
	return s == RunSucceeded || s == RunReduced || s == RunFailed || s == RunCancelled
}

// Budget is the hard limit for one run. Zero means "no limit" for that field,
// except MaxTurns and MaxWall, which must be set.
type Budget struct {
	MaxTurns        int           `json:"max_turns"`
	MaxToolCalls    int           `json:"max_tool_calls"`
	MaxSearches     int64         `json:"max_searches"`
	MaxFetches      int64         `json:"max_fetches"`
	MaxTokens       int64         `json:"max_tokens"` // input + output across the run
	MaxCostMicroUSD int64         `json:"max_cost_micro_usd"`
	MaxWall         time.Duration `json:"max_wall"`
}

// Spent is what a run has used so far.
type Spent struct {
	Turns        int   `json:"turns"`
	ToolCalls    int   `json:"tool_calls"`
	Searches     int64 `json:"searches"`
	Fetches      int64 `json:"fetches"`
	Tokens       int64 `json:"tokens"`
	CostMicroUSD int64 `json:"cost_micro_usd"`
	WallMillis   int64 `json:"wall_ms"`
}

// WebAccess configures Anthropic server web tools for a definition. The runner
// passes the remaining search and fetch budget as max_uses on every turn.
type WebAccess struct {
	AllowedDomains []string
	BlockedDomains []string // social platforms are always blocked in addition, unless SocialSearch is set
	// SocialSearch lets social platforms appear in web_search results. They are
	// still never fetched. It cannot be combined with AllowedDomains.
	SocialSearch bool
}

// Definition describes an agent. Features register definitions at startup.
type Definition struct {
	Name       string        // unique, e.g. "research.company"
	Feature    string        // ledger feature
	Role       llm.ModelRole // resolves the pinned model at run start
	System     string        // stable system prompt (cached)
	Tools      []string      // registered client tool names
	Web        *WebAccess    // nil: no web access
	Budget     Budget
	MaxTokens  int64  // per turn
	Effort     string // "" | "low" | "medium"
	Permission string // permission code the starting user needs, re-checked at run start and before internal-data tool calls
	// Prompt builds the first user message from the run input.
	Prompt func(ctx context.Context, tc ToolContext, input json.RawMessage) (string, error)
	// OnFinish runs after the run ends (any status), e.g. to mark a profile tab ready.
	OnFinish func(ctx context.Context, tc ToolContext, status RunStatus) error
}

// ToolClass says what a tool may do.
type ToolClass string

const (
	ToolRead    ToolClass = "READ"    // reads data the starting user may see
	ToolPropose ToolClass = "PROPOSE" // creates proposals; never writes records
)

// ToolContext is passed to tools and definition callbacks.
type ToolContext struct {
	DB    *gorm.DB // clean session; tools add tenant_id explicitly
	Actor profiles.Actor
	RunID uuid.UUID
	Agent string
	Model string
	Now   time.Time
}

// ToolResult is what a tool returns to the model and the run log.
type ToolResult struct {
	Content     string // text returned to the model
	IsError     bool
	Summary     string               // one line for the run log
	Sources     []proposals.Evidence // sources found, copied into the step
	ProposalIDs []uuid.UUID          // proposals created by a PROPOSE tool
}

// Tool is a client-side tool.
type Tool interface {
	Name() string
	Description() string
	InputSchema() map[string]any // JSON schema; strict (additionalProperties false, required listed)
	Class() ToolClass
	Permission() string // "" when no extra permission beyond the definition's
	PersonalData() bool // true when output may contain personal data
	Call(ctx context.Context, tc ToolContext, input json.RawMessage) (ToolResult, error)
}

// Registry holds tools and definitions.
type Registry struct {
	tools map[string]Tool
	defs  map[string]Definition
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{tools: map[string]Tool{}, defs: map[string]Definition{}}
}

// Errors.
var (
	ErrDuplicate    = errors.New("already registered")
	ErrUnknownTool  = errors.New("unknown tool")
	ErrUnknownAgent = errors.New("unknown agent")
	ErrForbidden    = errors.New("the starting user no longer has permission for this run")
	ErrBudget       = errors.New("run budget used up")
	ErrRunNotFound  = errors.New("run not found")
	ErrRunTerminal  = errors.New("run has already finished")

	ErrInvalidDefinition = errors.New("agent definition must set MaxTurns and MaxWall, and MaxSearches and MaxFetches when it has web access")
)

// RegisterTool adds a tool.
func (r *Registry) RegisterTool(t Tool) error {
	if _, ok := r.tools[t.Name()]; ok {
		return ErrDuplicate
	}
	r.tools[t.Name()] = t
	return nil
}

// Tool returns a registered tool.
func (r *Registry) Tool(name string) (Tool, bool) {
	t, ok := r.tools[name]
	return t, ok
}

// RegisterAgent adds a definition. All its tools must already be registered.
// MaxTurns and MaxWall must be set, and a definition with web access must set
// MaxSearches and MaxFetches, so every run has an enforceable limit.
func (r *Registry) RegisterAgent(d Definition) error {
	if _, ok := r.defs[d.Name]; ok {
		return ErrDuplicate
	}
	if d.Budget.MaxTurns <= 0 || d.Budget.MaxWall <= 0 {
		return ErrInvalidDefinition
	}
	if d.Web != nil && (d.Budget.MaxSearches <= 0 || d.Budget.MaxFetches <= 0) {
		return ErrInvalidDefinition
	}
	for _, n := range d.Tools {
		if _, ok := r.tools[n]; !ok {
			return ErrUnknownTool
		}
	}
	r.defs[d.Name] = d
	return nil
}

// Agent returns a registered definition.
func (r *Registry) Agent(name string) (Definition, bool) {
	d, ok := r.defs[name]
	return d, ok
}

// PermissionChecker checks a user's permission code (wired by the lead to rbac).
type PermissionChecker func(db *gorm.DB, userID uuid.UUID, code string) (bool, error)

// StartRequest starts a run.
type StartRequest struct {
	Agent       string
	Actor       profiles.Actor
	SubjectKind string
	SubjectID   *uuid.UUID
	Reason      string // why this run happened; required (audit and privacy)
	Input       json.RawMessage
	Budget      *Budget // optional override, may only lower the definition's limits
}

// WaitError is returned by Execute after it has set the run to WAITING (for
// example a retryable provider error). The River worker re-enqueues the run's
// job to run after Delay. Execute also stores models.AgentRun.NextAttemptAt.
type WaitError struct {
	Delay time.Duration
	Cause error
}

func (e *WaitError) Error() string {
	if e.Cause == nil {
		return "run waiting"
	}
	return "run waiting: " + e.Cause.Error()
}

func (e *WaitError) Unwrap() error { return e.Cause }

// Engine is the public face of the runtime.
//
// Method ownership (Wave 2):
//   - Q1 (queue*.go, worker*.go, engine_start.go): Start(ctx, db, StartRequest) (uuid.UUID, error),
//     Cancel(ctx, db, actor, runID) error, StartWorkers, StopWorkers, Periodic, the reaper.
//   - Q2 (runner*.go, budget*.go): Execute(ctx, db, tenantID, runID) error, which runs or
//     resumes one run to a terminal or WAITING status. The River worker calls it.
//
// Cancellation contract: Cancel sets models.AgentRun.CancelledBy (and moves a QUEUED run
// straight to CANCELLED). Execute checks CancelledBy at every control point and finishes
// the run as CANCELLED.
type Engine struct {
	Registry      *Registry
	LLM           llm.Client
	Models        llm.ModelResolver
	Proposals     *proposals.Service
	HasPermission PermissionChecker
	Now           func() time.Time

	// queue holds Q1's River client and worker state. Only Q1's files read or set it.
	queue any
}
