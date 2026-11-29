package agents

// worker.go (Q1): River workers for agent runs and periodic jobs.

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"

	"backend/models"

	"github.com/riverqueue/river"
	"gorm.io/gorm"
)

// qTenantBusySnooze is how long a job waits when its tenant is at the limit.
const qTenantBusySnooze = 10 * time.Second

// qRunWorker works one agent run by calling Engine.Execute.
type qRunWorker struct {
	river.WorkerDefaults[qRunArgs]
	e *Engine
	q *qState
}

// Work skips finished or deleted runs, waits out NextAttemptAt and the tenant
// limit by snoozing, then calls Execute. A *WaitError snoozes the job for its
// Delay (snoozes do not use up River attempts); other errors are retried by
// River up to MaxJobAttempts.
func (w *qRunWorker) Work(ctx context.Context, job *river.Job[qRunArgs]) error {
	a := job.Args
	db := w.q.db.Session(&gorm.Session{NewDB: true}).WithContext(ctx)

	var run models.AgentRun
	err := db.Select("id", "tenant_id", "status", "next_attempt_at").
		Where("id = ? AND tenant_id = ?", a.RunID, a.TenantID.String()).Take(&run).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil // deleted; nothing to do
	}
	if err != nil {
		return err
	}
	status := RunStatus(run.Status)
	if status.Terminal() {
		return nil
	}
	now := w.e.qNow()
	if status == RunWaiting && run.NextAttemptAt != nil && run.NextAttemptAt.After(now) {
		return river.JobSnooze(run.NextAttemptAt.Sub(now))
	}

	busy, err := w.q.qTenantBusy(db, run.TenantID, run.ID)
	if err != nil {
		return err
	}
	if busy {
		return river.JobSnooze(qTenantBusySnooze + time.Duration(rand.Int64N(int64(5*time.Second))))
	}

	err = w.e.Execute(ctx, w.q.db, a.TenantID, a.RunID)
	var we *WaitError
	if errors.As(err, &we) {
		d := we.Delay
		if d < time.Second {
			d = time.Second
		}
		return river.JobSnooze(d)
	}
	if err != nil {
		return fmt.Errorf("agent run %s: %w", a.RunID, err)
	}
	return nil
}

// qTenantBusy reports whether the tenant already has PerTenantLimit RUNNING
// runs other than this one. The check and Execute's claim are not atomic, so
// two workers starting at the same moment may go one over the limit.
func (q *qState) qTenantBusy(db *gorm.DB, tenantID string, runID any) (bool, error) {
	var n int64
	err := db.Model(&models.AgentRun{}).
		Where("tenant_id = ? AND status = ? AND id <> ?", tenantID, string(RunRunning), runID).
		Count(&n).Error
	if err != nil {
		return false, err
	}
	return n >= int64(q.cfg.PerTenantLimit), nil
}

// qPeriodicWorker runs a function registered with Periodic.
type qPeriodicWorker struct {
	river.WorkerDefaults[qPeriodicArgs]
	q *qState
}

func (w *qPeriodicWorker) Work(ctx context.Context, job *river.Job[qPeriodicArgs]) error {
	w.q.mu.Lock()
	fn := w.q.periodic[job.Args.Name]
	w.q.mu.Unlock()
	if fn == nil {
		// registered in another instance only; drop it rather than retry
		return river.JobCancel(fmt.Errorf("periodic job %q is not registered in this process", job.Args.Name))
	}
	if err := fn(ctx); err != nil {
		w.q.log.Error("agents: periodic job failed", "name", job.Args.Name, "error", err)
		return err
	}
	return nil
}

// qNow is Engine.Now or time.Now.
func (e *Engine) qNow() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}
