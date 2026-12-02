package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"backend/internal/llm"
	"backend/models"
	"backend/modules/profiles"
	"backend/modules/proposals"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/google/uuid"
	"go.opentelemetry.io/otel/trace"
	"gorm.io/gorm"
)

// Step kinds stored in models.AgentStep.Kind.
const (
	rKindModel      = "MODEL"
	rKindTool       = "TOOL"
	rKindServerTool = "SERVER_TOOL"
	rKindNote       = "NOTE"

	// rNotePrompt names the NOTE step that holds the first user message, so a
	// resumed run replays it exactly instead of calling Definition.Prompt again.
	rNotePrompt = "prompt"
)

// Error kinds stored in models.AgentRun.ErrorKind.
const (
	rErrKindForbidden     = "forbidden"
	rErrKindUnknownAgent  = "unknown_agent"
	rErrKindRefusal       = "refusal"
	rErrKindNotConfigured = "not_configured"
	rErrKindFatal         = "fatal"
	rErrKindPrompt        = "prompt"
	rErrKindBudget        = "budget"
	rErrKindLimit         = "limit"
)

// rDefaultTurnTokens is max_tokens for a turn when the definition sets none.
const rDefaultTurnTokens int64 = 8000

// rSocialDomains are always blocked for web tools when a definition uses a
// block list (the API takes an allow list or a block list, never both). With
// WebAccess.SocialSearch they are blocked for web_fetch only. Keep it in step
// with tools.SocialDomains.
var rSocialDomains = []string{
	"facebook.com", "fb.com", "instagram.com", "threads.net", "twitter.com", "x.com",
	"tiktok.com", "linkedin.com", "reddit.com", "snapchat.com", "pinterest.com",
	"youtube.com", "tumblr.com", "bsky.app", "mastodon.social", "vk.com", "weibo.com",
	"whatsapp.com", "telegram.org", "t.me",
}

// rExit ends Execute early. ret is what Execute returns.
type rExit struct{ ret error }

func (x rExit) Error() string { return "agents: run left the runner" }

// rToolUse is one client tool call requested by the model.
type rToolUse struct {
	ID    string
	Name  string
	Input json.RawMessage
}

// rModelMeta is stored in a MODEL step's Request column.
type rModelMeta struct {
	Model       string    `json:"model"`
	Served      string    `json:"served"`
	FellBack    bool      `json:"fell_back,omitempty"`
	StopReason  string    `json:"stop_reason"`
	MaxSearches int64     `json:"max_searches"`
	MaxFetches  int64     `json:"max_fetches"`
	Usage       llm.Usage `json:"usage"`
}

// rToolMeta is stored in a TOOL step's Request column.
type rToolMeta struct {
	ToolUseID   string          `json:"tool_use_id"`
	Input       json.RawMessage `json:"input"`
	ProposalIDs []uuid.UUID     `json:"proposal_ids,omitempty"`
}

// rConv is the conversation state, rebuilt from steps on resume and kept
// up to date while the run goes on.
type rConv struct {
	msgs       []anthropic.BetaMessageParam
	lastStop   string     // stop reason of the last model turn not yet acted on; "" when none
	pending    []rToolUse // tool calls of that turn
	done       []anthropic.BetaContentBlockParamUnion
	doneIDs    map[string]bool
	hadResults bool // a step produced sources or proposals
	nextSeq    int
}

// rRun is the state of one Execute call.
type rRun struct {
	e        *Engine
	db       *gorm.DB // clean session whose context outlives a shutdown
	run      models.AgentRun
	tenant   string
	attempt  int
	def      Definition
	haveDef  bool
	actor    profiles.Actor
	budget   Budget
	spent    Spent
	wallBase int64
	segStart time.Time
	tools    []anthropic.BetaToolUnionParam
	conv     rConv
	span     trace.Span // the invoke_agent span, set once the run is claimed
	outcome  rOutcome
}

// Execute runs or resumes one run to a terminal status or WAITING.
//
// It returns nil when the run finished (any terminal status), when it was
// already terminal, or when another worker owns it. It returns *WaitError
// after setting WAITING for a retryable provider error.
//
// Shutdown: when ctx is cancelled and nobody cancelled the run, Execute saves
// what was spent, leaves the run RUNNING and returns ctx.Err(). The reaper
// finds it by its stale HeartbeatAt and requeues it; the next attempt resumes
// from the last persisted step. No status write is attempted while the
// process is stopping, and the reaper is the one path that always sees it.
func (e *Engine) Execute(ctx context.Context, db *gorm.DB, tenantID, runID uuid.UUID) error {
	r := &rRun{
		e:      e,
		db:     db.Session(&gorm.Session{NewDB: true}).WithContext(context.WithoutCancel(ctx)),
		tenant: tenantID.String(),
	}
	err := r.execute(ctx, runID)
	var x rExit
	if errors.As(err, &x) {
		return x.ret
	}
	return err
}

func (e *Engine) rNow() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

func (r *rRun) now() time.Time { return r.e.rNow() }

func (r *rRun) execute(ctx context.Context, runID uuid.UUID) (retErr error) {
	if err := r.db.Where("tenant_id = ? AND id = ?", r.tenant, runID).First(&r.run).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrRunNotFound
		}
		return err
	}
	status := RunStatus(r.run.Status)
	if status.Terminal() || (status != RunQueued && status != RunWaiting) {
		return nil
	}
	claimed, err := r.claim()
	if err != nil || !claimed {
		return err
	}
	ctx = r.startRunSpan(ctx)
	defer func() { r.endRunSpan(retErr) }()

	if c, err := r.isCancelled(); err != nil {
		return err
	} else if c {
		return r.finish(ctx, RunCancelled, StopCancelled, "")
	}

	def, ok := r.e.Registry.rAgent(r.run.Agent)
	if !ok {
		return r.finish(ctx, RunFailed, StopUnknownAgent, rErrKindUnknownAgent)
	}
	r.def, r.haveDef = def, true

	if r.run.Model == "" && r.e.Models != nil {
		r.run.Model = r.e.Models.Model(def.Role)
		if r.run.Model != "" {
			if err := r.db.Model(&models.AgentRun{}).Where("tenant_id = ? AND id = ?", r.tenant, r.run.ID).Update("model", r.run.Model).Error; err != nil {
				return err
			}
		}
	}

	actor, ok, err := r.loadActor()
	if err != nil {
		return err
	}
	r.actor = actor
	if !ok {
		return r.finish(ctx, RunFailed, StopForbidden, rErrKindForbidden)
	}
	if allowed, err := r.permitted(def.Permission); err != nil {
		return err
	} else if !allowed {
		return r.finish(ctx, RunFailed, StopForbidden, rErrKindForbidden)
	}

	r.budget = r.def.Budget
	if r.run.Budget != "" {
		var b Budget
		if err := json.Unmarshal([]byte(r.run.Budget), &b); err == nil && b != (Budget{}) {
			r.budget = b
		}
	}
	if r.run.Spent != "" {
		_ = json.Unmarshal([]byte(r.run.Spent), &r.spent)
	}
	r.wallBase = r.spent.WallMillis

	tools, err := r.buildTools()
	if err != nil {
		return err
	}
	r.tools = tools

	var steps []models.AgentStep
	if err := r.db.Where("tenant_id = ? AND run_id = ?", r.tenant, r.run.ID).Order("seq ASC").Find(&steps).Error; err != nil {
		return err
	}
	conv, err := rRebuild(steps)
	if err != nil {
		return err
	}
	r.conv = conv

	if len(r.conv.msgs) == 0 {
		if err := r.startConversation(ctx); err != nil {
			return err
		}
	}
	return r.loop(ctx)
}

// claim moves the run to RUNNING with an attempt guard.
func (r *rRun) claim() (bool, error) {
	now := r.now()
	old := r.run.Attempt
	upd := map[string]any{
		"status":          string(RunRunning),
		"attempt":         old + 1,
		"heartbeat_at":    now,
		"next_attempt_at": nil,
	}
	if r.run.StartedAt == nil {
		upd["started_at"] = now
		r.run.StartedAt = &now
	}
	res := r.db.Model(&models.AgentRun{}).
		Where("tenant_id = ? AND id = ? AND status IN ? AND attempt = ?", r.tenant, r.run.ID, []string{string(RunQueued), string(RunWaiting)}, old).
		Updates(upd)
	if res.Error != nil {
		return false, res.Error
	}
	if res.RowsAffected == 0 {
		return false, nil
	}
	r.attempt = old + 1
	r.run.Attempt = r.attempt
	r.run.Status = string(RunRunning)
	r.segStart = now
	return true, nil
}

// rAgent reads a definition; a nil registry has none.
func (reg *Registry) rAgent(name string) (Definition, bool) {
	if reg == nil {
		return Definition{}, false
	}
	return reg.Agent(name)
}

// loadActor builds the starting user's Actor. ok is false when the user is
// gone or inactive.
func (r *rRun) loadActor() (profiles.Actor, bool, error) {
	a := profiles.Actor{UserID: r.run.StartedBy, TenantID: r.tenant}
	var u models.User
	err := r.db.Preload("PermissionOverrides.Permission").Preload("Departments").
		Where("tenant_id = ? AND id = ?", r.tenant, r.run.StartedBy).First(&u).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return a, false, nil
	}
	if err != nil {
		return a, false, err
	}
	a.User = &u
	if !u.IsActive {
		return a, false, nil
	}
	sensitive, err := r.permitted(profiles.PermViewSensitive)
	if err != nil {
		return a, false, err
	}
	a.CanSeeSensitive = sensitive
	return a, true, nil
}

// permitted checks a permission code for the starting user. An empty code
// passes. With no checker wired, every code fails.
func (r *rRun) permitted(code string) (bool, error) {
	if code == "" {
		return true, nil
	}
	if r.e.HasPermission == nil {
		return false, nil
	}
	return r.e.HasPermission(r.db, r.run.StartedBy, code)
}

func (r *rRun) toolCtx() ToolContext {
	return ToolContext{
		DB:    r.db.Session(&gorm.Session{NewDB: true}),
		Actor: r.actor,
		RunID: r.run.ID,
		Agent: r.run.Agent,
		Model: r.run.Model,
		Now:   r.now(),
	}
}

// buildTools converts the definition's client tools to strict tool params, in
// definition order so the cached prefix stays stable.
func (r *rRun) buildTools() ([]anthropic.BetaToolUnionParam, error) {
	out := make([]anthropic.BetaToolUnionParam, 0, len(r.def.Tools))
	for _, name := range r.def.Tools {
		t, ok := r.e.Registry.Tool(name)
		if !ok {
			return nil, fmt.Errorf("agents: %w: %s", ErrUnknownTool, name)
		}
		out = append(out, rToolParam(t))
	}
	return out, nil
}

// rToolParam builds a client tool from a Tool. Read tools are strict. Propose
// tools are not: their nested schemas together exceed the API's compiled
// grammar limit (400 "the compiled grammar is too large"), and code validates
// everything they receive.
func rToolParam(t Tool) anthropic.BetaToolUnionParam {
	schema := anthropic.BetaToolInputSchemaParam{}
	extra := map[string]any{}
	for k, v := range t.InputSchema() {
		switch k {
		case "type":
		case "properties":
			schema.Properties = v
		case "required":
			schema.Required = rStrings(v)
		default:
			extra[k] = v
		}
	}
	if schema.Properties == nil {
		schema.Properties = map[string]any{}
	}
	if _, ok := extra["additionalProperties"]; !ok {
		extra["additionalProperties"] = false
	}
	schema.ExtraFields = extra
	p := anthropic.BetaToolParam{Name: t.Name(), InputSchema: schema}
	if t.Class() != ToolPropose {
		p.Strict = anthropic.Bool(true)
	}
	if d := t.Description(); d != "" {
		p.Description = anthropic.String(d)
	}
	return anthropic.BetaToolUnionParam{OfTool: &p}
}

func rStrings(v any) []string {
	switch s := v.(type) {
	case []string:
		return s
	case []any:
		out := make([]string, 0, len(s))
		for _, x := range s {
			if str, ok := x.(string); ok {
				out = append(out, str)
			}
		}
		return out
	}
	return nil
}

// startConversation builds the first user message and stores it as a NOTE step.
func (r *rRun) startConversation(ctx context.Context) error {
	if r.def.Prompt == nil {
		return r.finish(ctx, RunFailed, StopError, rErrKindPrompt)
	}
	text, err := r.def.Prompt(ctx, r.toolCtx(), json.RawMessage(rOr(r.run.Input, "{}")))
	if err != nil {
		if ctx.Err() != nil {
			return r.shutdownOrCancel(ctx)
		}
		return r.finish(ctx, RunFailed, StopError, rErrKindPrompt)
	}
	msg := anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(text))
	raw, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	if _, err := r.addStep(rKindNote, rNotePrompt, "", string(raw), nil, "first user message", false, 0); err != nil {
		return err
	}
	r.conv.msgs = append(r.conv.msgs, msg)
	return nil
}

func rOr(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// loop alternates model turns and tool calls until the run leaves the runner.
func (r *rRun) loop(ctx context.Context) error {
	for {
		if r.conv.lastStop != "" {
			stop := r.conv.lastStop
			if len(r.conv.pending) > 0 && stop != string(anthropic.BetaStopReasonMaxTokens) {
				if err := r.runTools(ctx); err != nil {
					return err
				}
				continue
			}
			r.conv.lastStop = ""
			switch stop {
			case string(anthropic.BetaStopReasonPauseTurn):
				// server tools paused a long turn; send the conversation back as is
			case string(anthropic.BetaStopReasonMaxTokens), "model_context_window_exceeded":
				return r.limitStop(ctx, stop, rErrKindLimit)
			default:
				return r.finish(ctx, RunSucceeded, StopDone, "")
			}
		}
		if err := r.modelTurn(ctx); err != nil {
			return err
		}
	}
}

// tickWall updates the wall time spent across attempts.
func (r *rRun) tickWall() {
	r.spent.WallMillis = r.wallBase + r.now().Sub(r.segStart).Milliseconds()
}

// control runs the checks due before every model or tool call.
func (r *rRun) control(ctx context.Context, check func(Budget, Spent) string) error {
	r.tickWall()
	c, err := r.isCancelled()
	if err != nil {
		return err
	}
	if c {
		return r.finish(ctx, RunCancelled, StopCancelled, "")
	}
	if ctx.Err() != nil {
		return r.shutdownOrCancel(ctx)
	}
	if reason := check(r.budget, r.spent); reason != "" {
		return r.limitStop(ctx, reason, rErrKindBudget)
	}
	return nil
}

func (r *rRun) isCancelled() (bool, error) {
	var row struct{ CancelledBy *uuid.UUID }
	err := r.db.Model(&models.AgentRun{}).Select("cancelled_by").
		Where("tenant_id = ? AND id = ?", r.tenant, r.run.ID).Take(&row).Error
	if err != nil {
		return false, err
	}
	return row.CancelledBy != nil, nil
}

// limitStop ends a run that hit a limit: REDUCED with results, else FAILED.
func (r *rRun) limitStop(ctx context.Context, reason, kind string) error {
	if r.conv.hadResults {
		return r.finish(ctx, RunReduced, reason, "")
	}
	return r.finish(ctx, RunFailed, reason, kind)
}

func (r *rRun) guard() *gorm.DB {
	return r.db.Model(&models.AgentRun{}).
		Where("tenant_id = ? AND id = ? AND status = ? AND attempt = ?", r.tenant, r.run.ID, string(RunRunning), r.attempt)
}

func (r *rRun) spentJSON() string {
	b, _ := json.Marshal(r.spent)
	return string(b)
}

// finish sets a terminal status and calls OnFinish.
func (r *rRun) finish(ctx context.Context, status RunStatus, stop, kind string) error {
	r.tickWall()
	now := r.now()
	res := r.guard().Updates(map[string]any{
		"status":          string(status),
		"stop_reason":     stop,
		"error_kind":      kind,
		"finished_at":     now,
		"heartbeat_at":    now,
		"next_attempt_at": nil,
		"spent":           r.spentJSON(),
		"cost_micro":      r.spent.CostMicroUSD,
	})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return rExit{}
	}
	r.outcome = rOutcome{status: status, stop: stop, kind: kind}
	r.onFinish(ctx, status)
	return rExit{}
}

// onFinish calls the definition's OnFinish, if any. Its errors are logged.
func (r *rRun) onFinish(ctx context.Context, status RunStatus) {
	if !r.haveDef || r.def.OnFinish == nil {
		return
	}
	if err := r.def.OnFinish(context.WithoutCancel(ctx), r.toolCtx(), status); err != nil {
		r.e.logger().Error("agents: OnFinish failed", "run_id", r.run.ID, "agent", r.run.Agent, "error", err)
	}
}

// logger is the queue's logger, or slog.Default() when no queue is open.
func (e *Engine) logger() *slog.Logger {
	if q, err := e.qGet(); err == nil && q.log != nil {
		return q.log
	}
	return slog.Default()
}

// rNotifyFinish calls OnFinish for a run that was ended outside Execute (the
// reaper giving up on it, or a cancel while nothing was executing it). It is
// called after the final status is stored; failures are logged only.
func (e *Engine) rNotifyFinish(ctx context.Context, db *gorm.DB, tenantID string, runID uuid.UUID, status RunStatus) {
	r := &rRun{
		e:      e,
		db:     db.Session(&gorm.Session{NewDB: true}).WithContext(context.WithoutCancel(ctx)),
		tenant: tenantID,
	}
	if err := r.db.Where("tenant_id = ? AND id = ?", tenantID, runID).First(&r.run).Error; err != nil {
		e.logger().Error("agents: load finished run", "run_id", runID, "error", err)
		return
	}
	def, ok := e.Registry.rAgent(r.run.Agent)
	if !ok || def.OnFinish == nil {
		return
	}
	r.def, r.haveDef = def, true
	// The starting user may be gone by now; OnFinish still runs.
	actor, _, err := r.loadActor()
	if err != nil {
		e.logger().Error("agents: load actor of finished run", "run_id", runID, "error", err)
		return
	}
	r.actor = actor
	r.onFinish(ctx, status)
}

// wait sets WAITING with a backoff and hands the delay to the worker. A run
// that has already resumed too often fails instead of waiting for ever.
func (r *rRun) wait(ctx context.Context, cause error) error {
	if r.attempt-r.run.Crashes >= rMaxWaitAttempts {
		return r.limitStop(ctx, StopProviderUnavailable, rErrKindLimit)
	}
	r.tickWall()
	delay := rBackoff(r.attempt)
	next := r.now().Add(delay)
	res := r.guard().Updates(map[string]any{
		"status":          string(RunWaiting),
		"next_attempt_at": next,
		"heartbeat_at":    r.now(),
		"spent":           r.spentJSON(),
		"cost_micro":      r.spent.CostMicroUSD,
	})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return rExit{}
	}
	r.outcome = rOutcome{status: RunWaiting}
	return rExit{ret: &WaitError{Delay: delay, Cause: cause}}
}

// shutdownOrCancel handles a cancelled ctx: CANCELLED when a person cancelled
// the run, else the shutdown path (save Spent, leave RUNNING for the reaper,
// return ctx.Err()).
func (r *rRun) shutdownOrCancel(ctx context.Context) error {
	c, err := r.isCancelled()
	if err != nil {
		return err
	}
	if c {
		return r.finish(ctx, RunCancelled, StopCancelled, "")
	}
	r.tickWall()
	r.guard().Updates(map[string]any{"spent": r.spentJSON(), "cost_micro": r.spent.CostMicroUSD})
	return rExit{ret: ctx.Err()}
}

// progress saves Spent and the heartbeat after a step. It ends the call when
// another worker took the run over.
func (r *rRun) progress() error {
	r.tickWall()
	res := r.guard().Updates(map[string]any{
		"spent":        r.spentJSON(),
		"cost_micro":   r.spent.CostMicroUSD,
		"heartbeat_at": r.now(),
	})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return rExit{}
	}
	return nil
}

// addStep persists one step and returns its id.
func (r *rRun) addStep(kind, name, request, response string, sources []proposals.Evidence, summary string, isError bool, cost int64) (uuid.UUID, error) {
	id := uuid.New()
	for i := range sources {
		sources[i].StepID = &id
	}
	if sources == nil {
		sources = []proposals.Evidence{}
	}
	src, err := json.Marshal(sources)
	if err != nil {
		return id, err
	}
	step := models.AgentStep{
		TenantBaseModel: models.TenantBaseModel{BaseModel: models.BaseModel{ID: id}, TenantID: r.tenant},
		RunID:           r.run.ID,
		Seq:             r.conv.nextSeq,
		Kind:            kind,
		Name:            name,
		Request:         request,
		Response:        response,
		Sources:         string(src),
		Summary:         summary,
		IsError:         isError,
		CostMicro:       cost,
		At:              r.now(),
	}
	if err := r.db.Create(&step).Error; err != nil {
		return id, err
	}
	r.conv.nextSeq++
	if len(sources) > 0 {
		r.conv.hadResults = true
	}
	return id, nil
}

// turnRequest builds the next model turn.
func (r *rRun) turnRequest() llm.TurnRequest {
	uid, rid := r.run.StartedBy, r.run.ID
	feature := r.def.Feature
	if feature == "" {
		feature = r.run.Feature
	}
	maxTokens := r.def.MaxTokens
	if maxTokens <= 0 {
		maxTokens = rDefaultTurnTokens
	}
	req := llm.TurnRequest{
		Meta:        llm.CallMeta{TenantID: r.tenant, UserID: &uid, Feature: feature, RunID: &rid, Sensitive: true},
		Role:        r.def.Role,
		Model:       r.run.Model,
		Messages:    slices.Clone(r.conv.msgs),
		Tools:       r.tools,
		MaxTokens:   maxTokens,
		Effort:      r.def.Effort,
		CacheSystem: true,
		// each turn resends the whole conversation, so cache it
		CacheMessages: true,
	}
	if r.def.System != "" {
		req.System = []anthropic.BetaTextBlockParam{{Text: r.def.System}}
	}
	if w := r.def.Web; w != nil {
		s := &llm.ServerTools{
			MaxSearches: rRemainingSearches(r.budget, r.spent),
			MaxFetches:  rRemainingFetches(r.budget, r.spent),
		}
		switch {
		case len(w.AllowedDomains) > 0:
			s.AllowedDomains = append([]string(nil), w.AllowedDomains...)
		case w.SocialSearch:
			s.BlockedDomains = append([]string(nil), w.BlockedDomains...)
			s.FetchBlockedDomains = rMergeDomains(w.BlockedDomains, rSocialDomains)
		default:
			s.BlockedDomains = rMergeDomains(w.BlockedDomains, rSocialDomains)
		}
		req.Server = s
	}
	return req
}

func rMergeDomains(a, b []string) []string {
	out := make([]string, 0, len(a)+len(b))
	seen := map[string]bool{}
	for _, d := range append(append([]string(nil), a...), b...) {
		if d != "" && !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	return out
}

// account adds one model call's usage to Spent.
func (r *rRun) account(u llm.Usage, msg *anthropic.BetaMessage) {
	r.spent.Turns++
	r.spent.Tokens += u.InputTokens + u.OutputTokens + u.CacheReadTokens + u.CacheWriteTokens
	r.spent.CostMicroUSD += u.CostMicroUSD
	searches, fetches := u.WebSearches, u.WebFetches
	if msg != nil {
		// the usage counters are authoritative; the block count covers a
		// provider (or fake) that leaves them at zero
		var s, f int64
		for _, b := range msg.Content {
			if b.Type == "server_tool_use" {
				switch b.Name {
				case "web_search":
					s++
				case "web_fetch":
					f++
				}
			}
		}
		searches, fetches = max(searches, s), max(fetches, f)
	}
	r.spent.Searches += searches
	r.spent.Fetches += fetches
}

// modelTurn runs one model call and persists it.
func (r *rRun) modelTurn(ctx context.Context) error {
	if err := r.control(ctx, rCheckTurn); err != nil {
		return err
	}
	req := r.turnRequest()
	// Traced leaves an already traced client alone, so a turn has one span.
	resp, err := llm.Traced(r.e.LLM, r.e.Models).Turn(ctx, req)
	if err != nil {
		return r.turnFailed(ctx, req, resp, err)
	}
	if resp == nil || resp.Message == nil {
		return r.finish(ctx, RunFailed, StopError, rErrKindFatal)
	}
	r.account(resp.Usage, resp.Message)

	param := resp.Message.ToParam()
	raw, err := json.Marshal(param)
	if err != nil {
		return err
	}
	stop := string(resp.Message.StopReason)
	uses := rUsesFromMessage(resp.Message)
	meta, _ := json.Marshal(rModelMeta{
		Model: req.Model, Served: resp.Model, FellBack: resp.FellBack, StopReason: stop,
		MaxSearches: rServerMax(req.Server, true), MaxFetches: rServerMax(req.Server, false), Usage: resp.Usage,
	})
	summary := fmt.Sprintf("model turn %d: %s, %d tool calls", r.spent.Turns, stop, len(uses))
	if _, err := r.addStep(rKindModel, resp.Model, string(meta), string(raw), nil, summary, false, resp.Usage.CostMicroUSD); err != nil {
		return err
	}
	if err := r.addServerSteps(resp.Message); err != nil {
		return err
	}
	r.conv.msgs = append(r.conv.msgs, param)
	r.conv.lastStop = stop
	r.conv.pending = uses
	r.conv.done = nil
	r.conv.doneIDs = map[string]bool{}
	return r.progress()
}

func rServerMax(s *llm.ServerTools, searches bool) int64 {
	if s == nil {
		return 0
	}
	if searches {
		return s.MaxSearches
	}
	return s.MaxFetches
}

// turnFailed maps a failed model call to the run's next status.
func (r *rRun) turnFailed(ctx context.Context, req llm.TurnRequest, resp *llm.TurnResponse, err error) error {
	if resp != nil {
		// a refused turn is still billed; record it but keep it out of the conversation
		r.account(resp.Usage, resp.Message)
		meta, _ := json.Marshal(rModelMeta{Model: req.Model, Served: resp.Model, FellBack: resp.FellBack, StopReason: string(llm.KindOf(err)), Usage: resp.Usage})
		if _, serr := r.addStep(rKindModel, resp.Model, string(meta), "", nil, "model turn failed: "+string(llm.KindOf(err)), true, resp.Usage.CostMicroUSD); serr != nil {
			return serr
		}
	}
	if c, cerr := r.isCancelled(); cerr != nil {
		return cerr
	} else if c {
		return r.finish(ctx, RunCancelled, StopCancelled, "")
	}
	switch llm.KindOf(err) {
	case llm.KindRetryable:
		if errors.Is(ctx.Err(), context.Canceled) {
			return r.shutdownOrCancel(ctx)
		}
		return r.wait(ctx, err)
	case llm.KindRefusal:
		return r.finish(ctx, RunFailed, StopRefusal, rErrKindRefusal)
	case llm.KindNotConfigured:
		return r.finish(ctx, RunFailed, StopNotConfigured, rErrKindNotConfigured)
	case llm.KindCancelled:
		if ctx.Err() != nil {
			return r.shutdownOrCancel(ctx)
		}
		return r.finish(ctx, RunCancelled, StopCancelled, "")
	default:
		// the error holds the status, type and request id, never request content
		r.e.logger().Error("agents: model turn failed", "run_id", r.run.ID, "agent", r.run.Agent, "error", err)
		return r.finish(ctx, RunFailed, StopError, rErrKindFatal)
	}
}

// rUsesFromMessage lists the client tool calls in a response.
func rUsesFromMessage(m *anthropic.BetaMessage) []rToolUse {
	var out []rToolUse
	for _, b := range m.Content {
		if b.Type == "tool_use" {
			in := b.Input
			if len(in) == 0 {
				in = json.RawMessage("{}")
			}
			out = append(out, rToolUse{ID: b.ID, Name: b.Name, Input: in})
		}
	}
	return out
}

// rUsesFromParam lists the client tool calls in a stored assistant message.
func rUsesFromParam(m anthropic.BetaMessageParam) ([]rToolUse, error) {
	if m.OfAssistant == nil {
		return nil, nil
	}
	var out []rToolUse
	for _, c := range m.OfAssistant.Content {
		if u := c.OfToolUse; u != nil {
			in := json.RawMessage("{}")
			if u.Input != nil {
				b, err := json.Marshal(u.Input)
				if err != nil {
					return nil, err
				}
				in = b
			}
			out = append(out, rToolUse{ID: u.ID, Name: u.Name, Input: in})
		}
	}
	return out, nil
}

// runTools runs the pending tool calls of the last turn and appends their
// results as one user message.
func (r *rRun) runTools(ctx context.Context) error {
	if r.conv.doneIDs == nil {
		r.conv.doneIDs = map[string]bool{}
	}
	for _, u := range r.conv.pending {
		if r.conv.doneIDs[u.ID] {
			continue
		}
		if err := r.control(ctx, rCheckTool); err != nil {
			return err
		}
		if ok, err := r.permitted(r.def.Permission); err != nil {
			return err
		} else if !ok {
			return r.finish(ctx, RunFailed, StopForbidden, rErrKindForbidden)
		}
		block, err := r.callTool(ctx, u)
		if err != nil {
			return err
		}
		r.conv.done = append(r.conv.done, block)
		r.conv.doneIDs[u.ID] = true
	}
	r.conv.msgs = append(r.conv.msgs, anthropic.NewBetaUserMessage(r.conv.done...))
	r.conv.lastStop, r.conv.pending, r.conv.done, r.conv.doneIDs = "", nil, nil, map[string]bool{}
	return nil
}

// callTool runs one client tool and persists a TOOL step. Unknown tools,
// missing tool permissions and tool errors go back to the model as is_error
// results; they do not fail the run.
func (r *rRun) callTool(ctx context.Context, u rToolUse) (anthropic.BetaContentBlockParamUnion, error) {
	var res ToolResult
	tool, ok := r.e.Registry.Tool(u.Name)
	if ok && !slices.Contains(r.def.Tools, u.Name) {
		ok = false
	}
	spanName := rSpanUnknownName
	if ok {
		spanName = u.Name
	}
	spanCtx, endSpan := r.startToolSpan(ctx, spanName, u.ID)
	spanErr := rSpanInternal // stays when the call leaves early
	defer func() { endSpan(spanErr) }()
	failed := ""
	var cost int64 // spent on model calls the tool made itself
	switch {
	case !ok:
		failed = rSpanUnknownTool
		res = ToolResult{Content: "unknown tool: " + u.Name, IsError: true, Summary: "unknown tool " + u.Name}
	default:
		allowed, err := r.permitted(tool.Permission())
		if err != nil {
			return anthropic.BetaContentBlockParamUnion{}, err
		}
		if !allowed {
			failed = rSpanPermissionDenied
			res = ToolResult{Content: "permission denied for tool " + u.Name, IsError: true, Summary: u.Name + ": permission denied"}
			break
		}
		scoped, scope := llm.WithRunScope(spanCtx, r.run.ID)
		out, callErr := tool.Call(scoped, r.toolCtx(), u.Input)
		used := scope.Usage()
		cost = used.CostMicroUSD
		r.spent.CostMicroUSD += cost
		r.spent.Tokens += used.InputTokens + used.OutputTokens + used.CacheReadTokens + used.CacheWriteTokens
		if ctx.Err() != nil {
			spanErr = rSpanInterrupted
			return anthropic.BetaContentBlockParamUnion{}, r.shutdownOrCancel(ctx)
		}
		if callErr != nil {
			failed = rSpanToolFailed
			res = ToolResult{Content: "the tool failed: " + callErr.Error(), IsError: true, Summary: u.Name + ": error"}
		} else {
			res = out
			if out.IsError {
				failed = rSpanToolError
			}
		}
	}
	if res.Content == "" {
		res.Content = "(no output)"
	}
	if res.Summary == "" {
		res.Summary = u.Name
	}
	r.spent.ToolCalls++

	block := anthropic.NewBetaToolResultBlock(u.ID, res.Content, res.IsError)
	raw, err := json.Marshal(block)
	if err != nil {
		return block, err
	}
	meta, err := json.Marshal(rToolMeta{ToolUseID: u.ID, Input: u.Input, ProposalIDs: res.ProposalIDs})
	if err != nil {
		return block, err
	}
	sources := append([]proposals.Evidence(nil), res.Sources...)
	if _, err := r.addStep(rKindTool, u.Name, string(meta), string(raw), sources, res.Summary, res.IsError, cost); err != nil {
		return block, err
	}
	if len(res.ProposalIDs) > 0 {
		r.conv.hadResults = true
	}
	spanErr = failed
	return block, r.progress()
}

// rRebuild restores the conversation from persisted steps (in Seq order).
func rRebuild(steps []models.AgentStep) (rConv, error) {
	c := rConv{doneIDs: map[string]bool{}}
	flush := func() {
		if len(c.done) > 0 {
			c.msgs = append(c.msgs, anthropic.NewBetaUserMessage(c.done...))
		}
		c.lastStop, c.pending, c.done, c.doneIDs = "", nil, nil, map[string]bool{}
	}
	for _, s := range steps {
		if s.Seq >= c.nextSeq {
			c.nextSeq = s.Seq + 1
		}
		if rHasSources(s.Sources) {
			c.hadResults = true
		}
		switch s.Kind {
		case rKindNote:
			if s.Name != rNotePrompt {
				continue
			}
			var m anthropic.BetaMessageParam
			if err := json.Unmarshal([]byte(s.Response), &m); err != nil {
				return c, fmt.Errorf("agents: step %d: %w", s.Seq, err)
			}
			c.msgs = append(c.msgs, m)
		case rKindModel:
			if s.IsError || s.Response == "" {
				continue
			}
			flush()
			var m anthropic.BetaMessageParam
			if err := json.Unmarshal([]byte(s.Response), &m); err != nil {
				return c, fmt.Errorf("agents: step %d: %w", s.Seq, err)
			}
			var meta rModelMeta
			_ = json.Unmarshal([]byte(s.Request), &meta)
			uses, err := rUsesFromParam(m)
			if err != nil {
				return c, err
			}
			c.msgs = append(c.msgs, m)
			c.lastStop, c.pending = meta.StopReason, uses
		case rKindTool:
			var b anthropic.BetaContentBlockParamUnion
			if err := json.Unmarshal([]byte(s.Response), &b); err != nil {
				return c, fmt.Errorf("agents: step %d: %w", s.Seq, err)
			}
			var meta rToolMeta
			_ = json.Unmarshal([]byte(s.Request), &meta)
			if len(meta.ProposalIDs) > 0 {
				c.hadResults = true
			}
			c.done = append(c.done, b)
			c.doneIDs[meta.ToolUseID] = true
		}
	}
	// all calls of the last turn answered: the results message was sent (or is
	// due), so the next action is a model turn
	if c.lastStop != "" && len(c.pending) > 0 {
		all := true
		for _, u := range c.pending {
			if !c.doneIDs[u.ID] {
				all = false
				break
			}
		}
		if all {
			flush()
		}
	}
	return c, nil
}

func rHasSources(s string) bool {
	if s == "" || s == "[]" || s == "null" {
		return false
	}
	var ev []json.RawMessage
	if err := json.Unmarshal([]byte(s), &ev); err != nil {
		return false
	}
	return len(ev) > 0
}
