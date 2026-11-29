package agents

// queue_tasks.go: small named background tasks on the same River client as
// agent runs, in a queue of their own.
//
// A task is a name, a tenant id and a key. The job carries nothing else: the
// handler loads what it needs from its own tables, so no content is stored in
// job arguments. While a task is waiting or running, enqueueing the same name,
// tenant and key again does nothing. Delivery is at least once, so a handler
// must be safe to run twice for one key.

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"gorm.io/gorm"
)

const (
	qTaskQueue = "agents_tasks"
	qTaskKind  = "background_task"

	// qTaskDeadMargin is added to a task's timeout: a job still "running" after
	// that long belongs to a process that died.
	qTaskDeadMargin = time.Minute
)

// Task defaults.
const (
	DefaultTaskTimeout  = 4 * time.Minute
	DefaultTaskAttempts = 3
)

// Task is one delivery of a background task.
type Task struct {
	Name     string
	TenantID string // any non-empty string; it need not be a UUID
	Key      string
	// Delivery is 1 the first time and grows when an earlier delivery of the
	// same job ended in an error or was rescued from a dead process. A job
	// interrupted by shutdown comes back with the same number.
	Delivery int
}

// TaskHandler does the work of a task. A returned error makes the queue deliver
// it again later, up to TaskOptions.MaxAttempts. The error text is stored in
// the job table and logged, so it must not carry content. ctx is cancelled when
// the workers are stopped and expires after TaskOptions.Timeout.
type TaskHandler func(ctx context.Context, t Task) error

// TaskOptions configures a task. Zero values take the defaults.
type TaskOptions struct {
	// Timeout bounds one delivery. Default DefaultTaskTimeout.
	Timeout time.Duration
	// MaxAttempts is how many deliveries a failing task gets. Default
	// DefaultTaskAttempts.
	MaxAttempts int
}

type qTask struct {
	fn   TaskHandler
	opts TaskOptions
}

// qTaskArgs is the River job of one task. Unique by all three fields.
type qTaskArgs struct {
	Name     string `json:"name" river:"unique"`
	TenantID string `json:"tenant_id" river:"unique"`
	Key      string `json:"key" river:"unique"`
}

func (qTaskArgs) Kind() string { return qTaskKind }

// qTask returns the registered task. It uses its own lock: q.mu is held while
// StopWorkers waits for running jobs.
func (q *qState) qTask(name string) (qTask, bool) {
	q.taskMu.RLock()
	defer q.taskMu.RUnlock()
	t, ok := q.tasks[name]
	return t, ok
}

// HandleTask registers the handler of a named task. Call it after OpenQueue and
// before StartWorkers.
func (e *Engine) HandleTask(name string, opts TaskOptions, fn TaskHandler) error {
	q, err := e.qGet()
	if err != nil {
		return err
	}
	if name == "" || fn == nil {
		return errors.New("agents: HandleTask needs a name and a handler")
	}
	if opts.Timeout <= 0 {
		opts.Timeout = DefaultTaskTimeout
	}
	if opts.MaxAttempts <= 0 {
		opts.MaxAttempts = DefaultTaskAttempts
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.started {
		return fmt.Errorf("agents: task %q: register before StartWorkers", name)
	}
	q.taskMu.Lock()
	defer q.taskMu.Unlock()
	if _, ok := q.tasks[name]; ok {
		return fmt.Errorf("agents: task %q: %w", name, ErrDuplicate)
	}
	q.tasks[name] = qTask{fn: fn, opts: opts}
	return nil
}

// EnqueueTask queues a registered task. It does nothing when a job for the same
// name, tenant and key is already waiting or running. A job left "running" by a
// dead process is discarded first, so it does not block the new one.
//
// The insert is its own transaction: call it after your rows are committed, and
// handle the error, because nothing else will queue the task.
func (e *Engine) EnqueueTask(ctx context.Context, name, tenantID, key string) error {
	q, err := e.qGet()
	if err != nil {
		return err
	}
	t, ok := q.qTask(name)
	if !ok {
		return fmt.Errorf("agents: task %q is not registered", name)
	}
	if tenantID == "" || key == "" {
		return errors.New("agents: a task needs a tenant id and a key")
	}
	db := q.db.Session(&gorm.Session{NewDB: true}).WithContext(ctx)
	err = db.Exec(`UPDATE river_job SET state = ?, finalized_at = now()
		WHERE kind = ? AND state = ? AND attempted_at < ?
		  AND args->>'name' = ? AND args->>'tenant_id' = ? AND args->>'key' = ?`,
		string(rivertype.JobStateDiscarded), qTaskKind, string(rivertype.JobStateRunning), e.qDeadBefore(t),
		name, tenantID, key).Error
	if err != nil {
		return fmt.Errorf("agents: task %q: release stale job: %w", name, err)
	}
	_, err = q.client.Insert(ctx, qTaskArgs{Name: name, TenantID: tenantID, Key: key}, &river.InsertOpts{
		Queue:       qTaskQueue,
		MaxAttempts: t.opts.MaxAttempts,
		UniqueOpts:  river.UniqueOpts{ByArgs: true, ByState: qLiveStates},
	})
	if err != nil {
		return fmt.Errorf("agents: task %q: enqueue: %w", name, err)
	}
	return nil
}

// PendingTasks returns those of keys that have a job waiting (new, scheduled or
// due a retry) or running. A job "running" for longer than the task's timeout
// plus a margin belongs to a dead process and does not count.
func (e *Engine) PendingTasks(ctx context.Context, name, tenantID string, keys []string) ([]string, error) {
	q, err := e.qGet()
	if err != nil {
		return nil, err
	}
	t, ok := q.qTask(name)
	if !ok {
		return nil, fmt.Errorf("agents: task %q is not registered", name)
	}
	if len(keys) == 0 {
		return nil, nil
	}
	var out []string
	err = q.db.Session(&gorm.Session{NewDB: true}).WithContext(ctx).
		Raw(`SELECT DISTINCT args->>'key' FROM river_job
			WHERE kind = ? AND state IN (`+qStatesSQL()+`)
			  AND args->>'name' = ? AND args->>'tenant_id' = ? AND args->>'key' IN ?
			  AND NOT (state = 'running' AND attempted_at < ?)`,
			qTaskKind, name, tenantID, keys, e.qDeadBefore(t)).
		Scan(&out).Error
	if err != nil {
		return nil, fmt.Errorf("agents: task %q: find jobs: %w", name, err)
	}
	return out, nil
}

// qDeadBefore: a job of this task attempted before this time and still
// "running" is dead.
func (e *Engine) qDeadBefore(t qTask) time.Time {
	return e.qNow().Add(-(t.opts.Timeout + qTaskDeadMargin))
}

// TaskQueue is a handle on one task name, for features that should not depend
// on this package: they declare an interface with Enqueue and Pending.
type TaskQueue struct {
	e    *Engine
	name string
}

// TaskQueue returns the handle for a task name. Register the name with
// HandleTask before using it.
func (e *Engine) TaskQueue(name string) *TaskQueue { return &TaskQueue{e: e, name: name} }

// Enqueue is Engine.EnqueueTask for this task.
func (t *TaskQueue) Enqueue(ctx context.Context, tenantID, key string) error {
	return t.e.EnqueueTask(ctx, t.name, tenantID, key)
}

// Pending is Engine.PendingTasks for this task.
func (t *TaskQueue) Pending(ctx context.Context, tenantID string, keys []string) ([]string, error) {
	return t.e.PendingTasks(ctx, t.name, tenantID, keys)
}

// qTaskWorker runs the handler registered for a task's name.
type qTaskWorker struct {
	river.WorkerDefaults[qTaskArgs]
	q *qState
}

// Timeout is the task's own timeout in place of the agent run timeout.
func (w *qTaskWorker) Timeout(job *river.Job[qTaskArgs]) time.Duration {
	if t, ok := w.q.qTask(job.Args.Name); ok {
		return t.opts.Timeout
	}
	return DefaultTaskTimeout
}

func (w *qTaskWorker) Work(ctx context.Context, job *river.Job[qTaskArgs]) error {
	a := job.Args
	t, ok := w.q.qTask(a.Name)
	if !ok {
		// registered in another instance only: retry, so that one can take it
		return fmt.Errorf("task %q is not registered in this process", a.Name)
	}
	if err := t.fn(ctx, Task{Name: a.Name, TenantID: a.TenantID, Key: a.Key, Delivery: job.Attempt}); err != nil {
		return fmt.Errorf("task %q: %w", a.Name, err)
	}
	return nil
}
