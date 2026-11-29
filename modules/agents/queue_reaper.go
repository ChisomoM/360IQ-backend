package agents

// queue_reaper.go (Q1): recovers runs that lost their worker or their job.

import (
	"context"
	"fmt"
	"strings"
	"time"

	"backend/models"

	"github.com/google/uuid"
	"github.com/riverqueue/river/rivertype"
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
	Crashes  int
}

// qReap is one reaper pass. It works across tenants.
//
//   - RUNNING runs whose HeartbeatAt (or StartedAt, or UpdatedAt) is older than
//     StuckAfter count one crash. They go back to QUEUED and are re-enqueued;
//     on the crash that reaches MaxRunAttempts they become FAILED with
//     StopReason "stuck" and the definition's OnFinish is called.
//   - QUEUED runs older than RequeueAfter and WAITING runs whose NextAttemptAt
//     has passed, with no live River job, are enqueued again.
//
// A River job left "running" by a dead process would block the new job until
// River rescued it much later, so a running job older than StuckAfter does not
// count as live and is discarded before re-enqueueing.
func (e *Engine) qReap(ctx context.Context) (qReapResult, error) {
	var res qReapResult
	q, err := e.qGet()
	if err != nil {
		return res, err
	}
	db := q.db.Session(&gorm.Session{NewDB: true}).WithContext(ctx)
	now := e.qNow()
	staleBefore := now.Add(-q.cfg.StuckAfter)

	var stuck []qReapRow
	err = db.Model(&models.AgentRun{}).Select("id", "tenant_id", "attempt", "crashes").
		Where("status = ? AND COALESCE(heartbeat_at, started_at, updated_at) < ?", string(RunRunning), staleBefore).
		Order("updated_at").Limit(qReapBatch).Scan(&stuck).Error
	if err != nil {
		return res, fmt.Errorf("reaper: find stuck runs: %w", err)
	}
	for _, r := range stuck {
		if r.Crashes+1 >= q.cfg.MaxRunAttempts {
			ok, err := e.qFailStuck(db, r, now)
			if err != nil {
				return res, err
			}
			if ok {
				res.Failed++
				if err := q.qReleaseStaleJob(db, r.ID, staleBefore); err != nil {
					return res, err
				}
				e.rNotifyFinish(ctx, db, r.TenantID, r.ID, RunFailed)
			}
			continue
		}
		// Guard on attempt too: a worker that claims the run again in between wins.
		tx := db.Model(&models.AgentRun{}).
			Where("id = ? AND status = ? AND attempt = ?", r.ID, string(RunRunning), r.Attempt).
			Updates(map[string]any{"status": string(RunQueued), "crashes": r.Crashes + 1, "updated_at": now})
		if tx.Error != nil {
			return res, fmt.Errorf("reaper: requeue run %s: %w", r.ID, tx.Error)
		}
		if tx.RowsAffected == 0 {
			continue
		}
		res.Requeued++
		if err := q.qReleaseStaleJob(db, r.ID, staleBefore); err != nil {
			return res, err
		}
		e.qReenqueue(ctx, q, r)
	}

	var orphans []qReapRow
	err = db.Raw(`SELECT r.id, r.tenant_id, r.attempt, r.crashes FROM agent_runs r
		WHERE r.deleted_at IS NULL
		  AND ((r.status = ? AND r.updated_at < ?)
		    OR (r.status = ? AND (r.next_attempt_at IS NULL OR r.next_attempt_at <= ?)))
		  AND NOT EXISTS (SELECT 1 FROM river_job j
		    WHERE j.kind = ? AND j.state IN (`+qStatesSQL()+`) AND j.args->>'run_id' = r.id::text
		      AND NOT (j.state = 'running' AND j.attempted_at < ?))
		ORDER BY r.updated_at LIMIT ?`,
		string(RunQueued), now.Add(-q.cfg.RequeueAfter), string(RunWaiting), now, qRunKind, staleBefore, qReapBatch).
		Scan(&orphans).Error
	if err != nil {
		return res, fmt.Errorf("reaper: find runs without a job: %w", err)
	}
	for _, r := range orphans {
		if err := q.qReleaseStaleJob(db, r.ID, staleBefore); err != nil {
			return res, err
		}
		res.Enqueued++
		e.qReenqueue(ctx, q, r)
	}
	if res.Requeued+res.Failed+res.Enqueued > 0 {
		q.log.Info("agents: reaper", "requeued", res.Requeued, "failed", res.Failed, "enqueued", res.Enqueued)
	}
	return res, nil
}

// qReleaseStaleJob discards a run's River job that has been "running" since
// before staleBefore, so a new job for the run can be inserted.
func (q *qState) qReleaseStaleJob(db *gorm.DB, runID uuid.UUID, staleBefore time.Time) error {
	err := db.Exec(`UPDATE river_job SET state = ?, finalized_at = now()
		WHERE kind = ? AND state = ? AND attempted_at < ? AND args->>'run_id' = ?`,
		string(rivertype.JobStateDiscarded), qRunKind, string(rivertype.JobStateRunning), staleBefore, runID.String()).Error
	if err != nil {
		return fmt.Errorf("reaper: release stale job of run %s: %w", runID, err)
	}
	return nil
}

// qFailStuck marks a still-RUNNING run FAILED with StopReason "stuck".
func (e *Engine) qFailStuck(db *gorm.DB, r qReapRow, now time.Time) (bool, error) {
	tx := db.Model(&models.AgentRun{}).
		Where("id = ? AND status = ? AND attempt = ?", r.ID, string(RunRunning), r.Attempt).
		Updates(map[string]any{
			"status": string(RunFailed), "stop_reason": StopStuck, "error_kind": StopStuck,
			"crashes": r.Crashes + 1, "finished_at": now, "updated_at": now,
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
