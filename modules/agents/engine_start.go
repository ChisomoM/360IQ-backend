package agents

// engine_start.go (Q1): starting and cancelling runs.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"backend/models"
	"backend/modules/profiles"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ErrInvalidStart is wrapped by Start for a request that can never succeed as
// sent (no reason, no actor, bad input or a budget override above the
// definition's limits). Handlers can map it to 400.
var ErrInvalidStart = errors.New("invalid start request")

func qInvalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidStart, fmt.Sprintf(format, args...))
}

// Start validates req, stores a QUEUED run and enqueues its job.
//
// Checks: the agent is registered (ErrUnknownAgent); Reason is set and the
// actor has a user and a tenant (ErrInvalidStart); the actor holds the
// definition's Permission (ErrForbidden); a Budget override only lowers
// limits (ErrInvalidStart). The run is committed before the job is inserted;
// if the insert fails the error is logged, the id is still returned, and the
// reaper enqueues the run later.
func (e *Engine) Start(ctx context.Context, db *gorm.DB, req StartRequest) (uuid.UUID, error) {
	if e.Registry == nil {
		return uuid.Nil, ErrUnknownAgent
	}
	def, ok := e.Registry.Agent(req.Agent)
	if !ok {
		return uuid.Nil, ErrUnknownAgent
	}
	tenantID, err := qValidateStart(req)
	if err != nil {
		return uuid.Nil, err
	}
	budget, err := qMergeBudget(def.Budget, req.Budget)
	if err != nil {
		return uuid.Nil, err
	}
	sess := db.Session(&gorm.Session{NewDB: true}).WithContext(ctx)
	if def.Permission != "" {
		if e.HasPermission == nil {
			return uuid.Nil, ErrForbidden
		}
		allowed, err := e.HasPermission(sess, req.Actor.UserID, def.Permission)
		if err != nil {
			return uuid.Nil, fmt.Errorf("permission check: %w", err)
		}
		if !allowed {
			return uuid.Nil, ErrForbidden
		}
	}
	budgetJSON, err := json.Marshal(budget)
	if err != nil {
		return uuid.Nil, err
	}
	q, err := e.qGet()
	if err != nil {
		return uuid.Nil, err
	}

	run := models.AgentRun{
		Agent:       def.Name,
		Feature:     def.Feature,
		Status:      string(RunQueued),
		StartedBy:   req.Actor.UserID,
		SubjectKind: req.SubjectKind,
		SubjectID:   req.SubjectID,
		Reason:      strings.TrimSpace(req.Reason),
		Input:       string(req.Input),
		Budget:      string(budgetJSON),
		Spent:       "{}",
	}
	run.TenantID = req.Actor.TenantID
	err = sess.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT set_config('app.tenant_id', ?, true)", run.TenantID).Error; err != nil {
			return err
		}
		return tx.Create(&run).Error
	})
	if err != nil {
		return uuid.Nil, fmt.Errorf("store run: %w", err)
	}
	if err := q.qEnqueue(ctx, tenantID, run.ID, time.Time{}); err != nil {
		q.log.Error("agents: enqueue after commit failed; the reaper will retry", "run_id", run.ID, "error", err)
	}
	return run.ID, nil
}

// qValidateStart checks the request fields that need no database and returns
// the tenant id as a UUID.
func qValidateStart(req StartRequest) (uuid.UUID, error) {
	if strings.TrimSpace(req.Reason) == "" {
		return uuid.Nil, qInvalid("reason is required")
	}
	if req.Actor.UserID == uuid.Nil {
		return uuid.Nil, qInvalid("actor user is required")
	}
	tenantID, err := uuid.Parse(req.Actor.TenantID)
	if err != nil {
		return uuid.Nil, qInvalid("actor tenant must be a UUID")
	}
	if len(req.Input) > 0 && !json.Valid(req.Input) {
		return uuid.Nil, qInvalid("input is not valid JSON")
	}
	return tenantID, nil
}

// qMergeBudget applies an optional override to the definition's budget. A
// field set in the override (non-zero) replaces the definition's value; it
// must be positive and, when the definition's value is non-zero (a limit),
// not above it. The result must have MaxTurns and MaxWall set.
func qMergeBudget(def Budget, o *Budget) (Budget, error) {
	b := def
	if o != nil {
		var err error
		lower := func(name string, d, v int64) int64 {
			if err != nil || v == 0 {
				return d
			}
			if v < 0 {
				err = qInvalid("budget %s must not be negative", name)
				return d
			}
			if d != 0 && v > d {
				err = qInvalid("budget %s may only lower the limit (%d > %d)", name, v, d)
				return d
			}
			return v
		}
		b.MaxTurns = int(lower("max_turns", int64(def.MaxTurns), int64(o.MaxTurns)))
		b.MaxToolCalls = int(lower("max_tool_calls", int64(def.MaxToolCalls), int64(o.MaxToolCalls)))
		b.MaxSearches = lower("max_searches", def.MaxSearches, o.MaxSearches)
		b.MaxFetches = lower("max_fetches", def.MaxFetches, o.MaxFetches)
		b.MaxTokens = lower("max_tokens", def.MaxTokens, o.MaxTokens)
		b.MaxCostMicroUSD = lower("max_cost_micro_usd", def.MaxCostMicroUSD, o.MaxCostMicroUSD)
		b.MaxWall = time.Duration(lower("max_wall", int64(def.MaxWall), int64(o.MaxWall)))
		if err != nil {
			return def, err
		}
	}
	if b.MaxTurns <= 0 || b.MaxWall <= 0 {
		return def, qInvalid("budget needs max_turns and max_wall")
	}
	return b, nil
}

// ErrCancelForbidden is returned when someone other than the starter or an
// admin tries to cancel a run.
var ErrCancelForbidden = errors.New("only the person who started the run or an admin may cancel it")

// qMayCancel: the person who started the run, or an admin of the tenant.
func qMayCancel(actor profiles.Actor, startedBy uuid.UUID) bool {
	if actor.UserID == startedBy {
		return true
	}
	u := actor.User
	if u == nil || u.ID != actor.UserID || u.TenantID != actor.TenantID || !u.IsActive {
		return false
	}
	return u.RoleSlug == "admin" || u.RoleSlug == "super_admin"
}

// Cancel asks a run to stop. It sets CancelledBy; a QUEUED or WAITING run goes
// straight to CANCELLED (nothing is executing it), and a RUNNING run is
// finished as CANCELLED by Execute at its next check. The run must belong to
// the actor's tenant (ErrRunNotFound otherwise); a finished run returns
// ErrRunTerminal. Only the starter or an admin may cancel
// (ErrCancelForbidden); an admin is recognised from actor.User.
func (e *Engine) Cancel(ctx context.Context, db *gorm.DB, actor profiles.Actor, runID uuid.UUID) error {
	if actor.TenantID == "" || actor.UserID == uuid.Nil {
		return ErrRunNotFound
	}
	now := e.qNow()
	sess := db.Session(&gorm.Session{NewDB: true}).WithContext(ctx)
	finished := false
	err := sess.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT set_config('app.tenant_id', ?, true)", actor.TenantID).Error; err != nil {
			return err
		}
		var run models.AgentRun
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Select("id", "status", "started_by").
			Where("id = ? AND tenant_id = ?", runID, actor.TenantID).Take(&run).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrRunNotFound
		}
		if err != nil {
			return err
		}
		if !qMayCancel(actor, run.StartedBy) {
			return ErrCancelForbidden
		}
		status := RunStatus(run.Status)
		if status.Terminal() {
			return ErrRunTerminal
		}
		upd := map[string]any{"cancelled_by": actor.UserID, "updated_at": now}
		if status == RunQueued || status == RunWaiting {
			upd["status"] = string(RunCancelled)
			upd["stop_reason"] = StopCancelled
			upd["finished_at"] = now
			finished = true
		}
		return tx.Model(&models.AgentRun{}).Where("id = ?", run.ID).Updates(upd).Error
	})
	if err == nil && finished {
		e.rNotifyFinish(ctx, db, actor.TenantID, runID, RunCancelled)
	}
	return err
}
