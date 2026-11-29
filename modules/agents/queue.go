package agents

// queue.go (Q1): the River client that carries agent runs, periodic jobs and
// background tasks (queue_tasks.go).
//
// River lives on its own small pgx pool. Runs are stored with GORM first and
// enqueued right after the commit; River cannot share a GORM transaction, so
// the reaper (queue_reaper.go) re-enqueues any run whose insert was lost.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivertype"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// QueueConfig configures the run queue. Zero values take the defaults noted
// on each field.
type QueueConfig struct {
	// DSN is the PostgreSQL URL River connects with (the app role). Empty: taken
	// from the GORM connection passed to OpenQueue.
	DSN string
	// MaxConns is the size of River's own pgx pool. Default 5.
	MaxConns int32
	// MaxWorkers is the global number of runs worked at once in this process.
	// Each run uses the app's GORM pool (25 connections) for short queries, so
	// keep it well below that. Default 4.
	MaxWorkers int
	// TaskWorkers is the number of background tasks (HandleTask) worked at once
	// in this process, apart from MaxWorkers. Default 4.
	TaskWorkers int
	// PerTenantLimit is the number of RUNNING runs one tenant may have at once.
	// A job over the limit is snoozed briefly. Default 2.
	PerTenantLimit int
	// JobTimeout bounds one River job (one Execute call). Default 30 minutes.
	JobTimeout time.Duration
	// MaxJobAttempts is how many times River retries a job whose Execute
	// returned an ordinary error. Default 5.
	MaxJobAttempts int
	// StuckAfter: a RUNNING run with no heartbeat for this long is reaped.
	// Default 15 minutes.
	StuckAfter time.Duration
	// MaxRunAttempts: a run found stuck this many times goes to FAILED with
	// StopReason "stuck" instead of back to QUEUED. Waiting out a provider
	// outage does not count. Default 3.
	MaxRunAttempts int
	// ReaperInterval is how often the reaper runs. Default 1 minute.
	ReaperInterval time.Duration
	// RequeueAfter: a QUEUED run older than this with no live River job is
	// re-enqueued. Default 2 minutes.
	RequeueAfter time.Duration
	// Logger receives queue and River logs. Default slog.Default().
	Logger *slog.Logger
}

func (c QueueConfig) qWithDefaults() QueueConfig {
	if c.MaxConns <= 0 {
		c.MaxConns = 5
	}
	if c.MaxWorkers <= 0 {
		c.MaxWorkers = 4
	}
	if c.TaskWorkers <= 0 {
		c.TaskWorkers = 4
	}
	if c.PerTenantLimit <= 0 {
		c.PerTenantLimit = 2
	}
	if c.JobTimeout <= 0 {
		c.JobTimeout = 30 * time.Minute
	}
	if c.MaxJobAttempts <= 0 {
		c.MaxJobAttempts = 5
	}
	if c.StuckAfter <= 0 {
		c.StuckAfter = 15 * time.Minute
	}
	if c.MaxRunAttempts <= 0 {
		c.MaxRunAttempts = 3
	}
	if c.ReaperInterval <= 0 {
		c.ReaperInterval = time.Minute
	}
	if c.RequeueAfter <= 0 {
		c.RequeueAfter = 2 * time.Minute
	}
	if c.Logger == nil {
		c.Logger = slog.Default()
	}
	return c
}

const (
	qRunQueue      = "agents"
	qPeriodicQueue = "agents_periodic"
	qRunKind       = "agent_run"
	qPeriodicKind  = "agent_periodic"
	qReaperName    = "agents.reaper"
)

// qLiveStates are the River job states that count as "a job is still coming"
// for uniqueness and for the reaper. Completed, cancelled and discarded jobs
// do not block a new job for the same run.
var qLiveStates = []rivertype.JobState{
	rivertype.JobStateAvailable,
	rivertype.JobStatePending,
	rivertype.JobStateRunning,
	rivertype.JobStateRetryable,
	rivertype.JobStateScheduled,
}

// qRunArgs is the River job for one agent run. Unique by run id.
type qRunArgs struct {
	TenantID uuid.UUID `json:"tenant_id"`
	RunID    uuid.UUID `json:"run_id" river:"unique"`
}

func (qRunArgs) Kind() string { return qRunKind }

// qPeriodicArgs is the River job for one periodic function, by name.
type qPeriodicArgs struct {
	Name string `json:"name" river:"unique"`
}

func (qPeriodicArgs) Kind() string { return qPeriodicKind }

// qState is what Engine.queue holds.
type qState struct {
	cfg    QueueConfig
	db     *gorm.DB
	pool   *pgxpool.Pool
	client *river.Client[pgx.Tx]
	log    *slog.Logger

	mu       sync.Mutex
	periodic map[string]func(ctx context.Context) error
	started  bool
	stopped  bool

	taskMu sync.RWMutex
	tasks  map[string]qTask
}

var errQNoQueue = errors.New("agents: queue not opened (call OpenQueue first)")

func (e *Engine) qGet() (*qState, error) {
	q, ok := e.queue.(*qState)
	if !ok || q == nil {
		return nil, errQNoQueue
	}
	return q, nil
}

// OpenQueue builds the River client for this engine on its own pgx pool and
// registers the run worker, the periodic worker and the reaper. db is the app
// GORM connection the workers pass to Execute. Call it once at startup, after
// Migrate, then register Periodic jobs, then StartWorkers.
func (e *Engine) OpenQueue(ctx context.Context, db *gorm.DB, cfg QueueConfig) error {
	if e.queue != nil {
		return errors.New("agents: queue already opened")
	}
	if db == nil {
		return errors.New("agents: OpenQueue needs a database")
	}
	cfg = cfg.qWithDefaults()
	dsn := cfg.DSN
	if dsn == "" {
		var err error
		if dsn, err = qDSNFromGorm(db); err != nil {
			return err
		}
	}
	pcfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return fmt.Errorf("agents: parse queue DSN: %w", err)
	}
	pcfg.MaxConns = cfg.MaxConns
	pool, err := pgxpool.NewWithConfig(ctx, pcfg)
	if err != nil {
		return fmt.Errorf("agents: open queue pool: %w", err)
	}

	q := &qState{cfg: cfg, db: db, pool: pool, log: cfg.Logger, periodic: map[string]func(context.Context) error{}, tasks: map[string]qTask{}}
	workers := river.NewWorkers()
	if err := river.AddWorkerSafely[qRunArgs](workers, &qRunWorker{e: e, q: q}); err != nil {
		pool.Close()
		return err
	}
	if err := river.AddWorkerSafely[qPeriodicArgs](workers, &qPeriodicWorker{q: q}); err != nil {
		pool.Close()
		return err
	}
	if err := river.AddWorkerSafely[qTaskArgs](workers, &qTaskWorker{q: q}); err != nil {
		pool.Close()
		return err
	}
	client, err := river.NewClient(riverpgxv5.New(pool), &river.Config{
		Queues: map[string]river.QueueConfig{
			qRunQueue:      {MaxWorkers: cfg.MaxWorkers},
			qPeriodicQueue: {MaxWorkers: 2},
			qTaskQueue:     {MaxWorkers: cfg.TaskWorkers},
		},
		Workers:              workers,
		JobTimeout:           cfg.JobTimeout,
		RescueStuckJobsAfter: cfg.JobTimeout + 10*time.Minute,
		MaxAttempts:          cfg.MaxJobAttempts,
		Logger:               cfg.Logger,
		// The app role does not own River's indexes, so it cannot reindex them.
		ReindexerIndexNames: []string{},
	})
	if err != nil {
		pool.Close()
		return fmt.Errorf("agents: river client: %w", err)
	}
	q.client = client
	e.queue = q

	return e.Periodic(qReaperName, cfg.ReaperInterval, func(ctx context.Context) error {
		_, err := e.qReap(ctx)
		return err
	})
}

// qDSNFromGorm returns the DSN a GORM PostgreSQL connection was opened with.
func qDSNFromGorm(db *gorm.DB) (string, error) {
	if d, ok := db.Dialector.(*postgres.Dialector); ok && d.Config != nil && d.Config.DSN != "" {
		return d.Config.DSN, nil
	}
	return "", errors.New("agents: no DSN given and none found on the GORM connection")
}

// qEnqueue inserts the job for a run. A live job for the same run is kept
// (unique by run id), so calling it again is harmless.
func (q *qState) qEnqueue(ctx context.Context, tenantID, runID uuid.UUID, at time.Time) error {
	opts := &river.InsertOpts{
		Queue:      qRunQueue,
		UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: qLiveStates},
	}
	if !at.IsZero() {
		opts.ScheduledAt = at
	}
	_, err := q.client.Insert(ctx, qRunArgs{TenantID: tenantID, RunID: runID}, opts)
	return err
}

// Periodic registers fn to run every interval (also once when workers start)
// as a River periodic job. Only the elected River leader enqueues periodic
// jobs, so with several app instances fn runs once per interval, not once per
// instance. A run of fn that is still going blocks the next one. Errors are
// logged and not retried; the next interval runs again. Register before
// StartWorkers. name must be unique and match River's ID format (letters,
// digits, '_', '-', '.', ':', '/').
func (e *Engine) Periodic(name string, interval time.Duration, fn func(ctx context.Context) error) error {
	q, err := e.qGet()
	if err != nil {
		return err
	}
	if fn == nil || interval <= 0 || name == "" {
		return errors.New("agents: Periodic needs a name, a positive interval and a function")
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if _, ok := q.periodic[name]; ok {
		return fmt.Errorf("agents: periodic job %q: %w", name, ErrDuplicate)
	}
	_, err = q.client.PeriodicJobs().AddSafely(river.NewPeriodicJob(
		river.PeriodicInterval(interval),
		func() (river.JobArgs, *river.InsertOpts) {
			return qPeriodicArgs{Name: name}, &river.InsertOpts{
				Queue:       qPeriodicQueue,
				MaxAttempts: 1,
				UniqueOpts:  river.UniqueOpts{ByArgs: true, ByState: qLiveStates},
			}
		},
		&river.PeriodicJobOpts{ID: name, RunOnStart: true},
	))
	if err != nil {
		return fmt.Errorf("agents: periodic job %q: %w", name, err)
	}
	q.periodic[name] = fn
	return nil
}

// StartWorkers starts working runs and periodic jobs. ctx should live for the
// whole process (context.Background() is fine); stop with StopWorkers.
func (e *Engine) StartWorkers(ctx context.Context) error {
	q, err := e.qGet()
	if err != nil {
		return err
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.started {
		return errors.New("agents: workers already started")
	}
	if err := q.client.Start(ctx); err != nil {
		return fmt.Errorf("agents: start workers: %w", err)
	}
	q.started = true
	return nil
}

// StopWorkers stops fetching new jobs and waits for running jobs until ctx is
// done; then it cancels the jobs still running (their runs are picked up again
// by the reaper or River's retry) and closes River's pool. Safe to call when
// workers were never started.
func (e *Engine) StopWorkers(ctx context.Context) error {
	q, err := e.qGet()
	if err != nil {
		return err
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.stopped {
		return nil
	}
	q.stopped = true
	var stopErr error
	if q.started {
		stopErr = q.client.Stop(ctx)
		if stopErr != nil && ctx.Err() != nil {
			hard, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			stopErr = q.client.StopAndCancel(hard)
			cancel()
		}
	}
	q.pool.Close()
	return stopErr
}
