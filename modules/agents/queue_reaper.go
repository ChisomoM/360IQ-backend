package agents

// queue_reaper.go (Q1): recovers runs that lost their worker or their job.

import (
	"context"
	"fmt"
	"strings"
	"time"

	"backend/models"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// qReapBatch bounds the rows one reaper pass handles per kind.
const qReapBatch = 200

// qReapResult counts what one reaper pass did.
type qReapResult struct {
	Requeued int // RUNNING runs put back to QUEUED and re-enqueued
	Failed   int // RUNNING runs given up on (StopReason "stuck")
	Enqueued int // QUEUED or WAITING runs with no live job, enqueued again
}

type qReapRow struct {
	ID       uuid.UUID
	TenantID string
	Attempt  int
}

// qReap is one reaper pass. It works across tenants.
//
//   - RUNNING runs whose HeartbeatAt (or StartedAt, or UpdatedAt) is older than
//     StuckAfter go back to QUEUED and are re-enqueued while Attempt is below
//     MaxRunAttempts; otherwise they become FAILED with StopReason "stuck".
//   - QUEUED runs older than RequeueAfter and WAITING runs whose NextAttemptAt
//     has passed, with no live River job, are enqueued again; if their Attempt
//     has reached MaxRunAttempts they become FAILED instead.
func (e *Engine) qReap(ctx context.Context) (qReapResult, error) {
	var res qReapResult
	q, err := e.qGet()
	if err != nil {
		return res, err
	}
	db := q.db.Session(&gorm.Session{NewDB: true}).WithContext(ctx)
	now := e.qNow()

	var stuck []qReapRow
	err = db.Model(&models.AgentRun{}).Select("id", "tenant_id", "attempt").
		Where("status = ? AND COALESCE(heartbeat_at, started_at, updated_at) < ?", string(RunRunning), now.Add(-q.cfg.StuckAfter)).
		Order("updated_at").Limit(qReapBatch).Scan(&stuck).Error
	if err != nil {
		return res, fmt.Errorf("reaper: find stuck runs: %w", err)
	}
	for _, r := range stuck {
		if r.Attempt >= q.cfg.MaxRunAttempts {
			ok, err := e.qFailStuck(db, r, []string{string(RunRunning)}, now)
			if err != nil {
				return res, err
			}
			if ok {
				res.Failed++
			}
			continue
		}
		// Guard on attempt too: a worker that claims the run again in between wins.
		tx := db.Model(&models.AgentRun{}).
			Where("id = ? AND status = ? AND attempt = ?", r.ID, string(RunRunning), r.Attempt).
			Updates(map[string]any{"status": string(RunQueued), "updated_at": now})
		if tx.Error != nil {
			return res, fmt.Errorf("reaper: requeue run %s: %w", r.ID, tx.Error)
		}
		if tx.RowsAffected == 0 {
			continue
		}
		res.Requeued++
		e.qReenqueue(ctx, q, r)
	}

	var orphans []qReapRow
	err = db.Raw(`SELECT r.id, r.tenant_id, r.attempt FROM agent_runs r
		WHERE r.deleted_at IS NULL
		  AND ((r.status = ? AND r.updated_at < ?)
		    OR (r.status = ? AND (r.next_attempt_at IS NULL OR r.next_attempt_at <= ?)))
		  AND NOT EXISTS (SELECT 1 FROM river_job j
		    WHERE j.kind = ? AND j.state IN (`+qStatesSQL()+`) AND j.args->>'run_id' = r.id::text)
		ORDER BY r.updated_at LIMIT ?`,
		string(RunQueued), now.Add(-q.cfg.RequeueAfter), string(RunWaiting), now, qRunKind, qReapBatch).
		Scan(&orphans).Error
	if err != nil {
		return res, fmt.Errorf("reaper: find runs without a job: %w", err)
	}
	for _, r := range orphans {
		if r.Attempt >= q.cfg.MaxRunAttempts {
			ok, err := e.qFailStuck(db, r, []string{string(RunQueued), string(RunWaiting)}, now)
			if err != nil {
				return res, err
			}
			if ok {
				res.Failed++
			}
			continue
		}
		res.Enqueued++
		e.qReenqueue(ctx, q, r)
	}
	if res.Requeued+res.Failed+res.Enqueued > 0 {
		q.log.Info("agents: reaper", "requeued", res.Requeued, "failed", res.Failed, "enqueued", res.Enqueued)
	}
	return res, nil
}

// qFailStuck marks a run FAILED with StopReason "stuck" if it is still in one
// of the given statuses. OnFinish is not called here (see the Q1 report).
func (e *Engine) qFailStuck(db *gorm.DB, r qReapRow, from []string, now time.Time) (bool, error) {
	tx := db.Model(&models.AgentRun{}).
		Where("id = ? AND status IN ? AND attempt = ?", r.ID, from, r.Attempt).
		Updates(map[string]any{
			"status": string(RunFailed), "stop_reason": "stuck", "error_kind": "stuck",
			"finished_at": now, "updated_at": now,
		})
	if tx.Error != nil {
		return false, fmt.Errorf("reaper: fail run %s: %w", r.ID, tx.Error)
	}
	return tx.RowsAffected > 0, nil
}

func (e *Engine) qReenqueue(ctx context.Context, q *qState, r qReapRow) {
	tid, err := uuid.Parse(r.TenantID)
	if err != nil {
		q.log.Error("agents: reaper: tenant id is not a UUID", "run_id", r.ID, "tenant_id", r.TenantID)
		return
	}
	if err := q.qEnqueue(ctx, tid, r.ID, time.Time{}); err != nil {
		q.log.Error("agents: reaper: enqueue failed", "run_id", r.ID, "error", err)
	}
}

// qStatesSQL is qLiveStates as a SQL list of literals (fixed values, not input).
func qStatesSQL() string {
	parts := make([]string, len(qLiveStates))
	for i, s := range qLiveStates {
		parts[i] = "'" + string(s) + "'"
	}
	return strings.Join(parts, ",")
}
