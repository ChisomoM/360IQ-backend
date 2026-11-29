package agents

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"backend/internal/testdb"
	"backend/models"
	"backend/modules/profiles"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// qTestEngine returns an engine on a fresh schema with the agent tables, River's
// tables and an opened (not started) queue. allow decides the permission check.
func qTestEngine(t *testing.T, allow bool) (*Engine, *gorm.DB) {
	t.Helper()
	db := testdb.Open(t)
	var schema string
	if err := db.Raw("SELECT current_schema()").Scan(&schema).Error; err != nil {
		t.Fatal(err)
	}
	dsn := testdb.URL(t)
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	dsn += sep + "search_path=" + schema
	ctx := context.Background()
	if err := Migrate(ctx, db, dsn); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	r := NewRegistry()
	if err := r.RegisterAgent(Definition{Name: "test.agent", Feature: "test", Permission: "documents.read", Budget: qTestDefBudget()}); err != nil {
		t.Fatal(err)
	}
	e := &Engine{
		Registry:      r,
		HasPermission: func(*gorm.DB, uuid.UUID, string) (bool, error) { return allow, nil },
	}
	if err := e.OpenQueue(ctx, db, QueueConfig{DSN: dsn}); err != nil {
		t.Fatalf("open queue: %v", err)
	}
	t.Cleanup(func() { _ = e.StopWorkers(context.Background()) })
	return e, db
}

func qJobCount(t *testing.T, db *gorm.DB, runID uuid.UUID) int64 {
	t.Helper()
	var n int64
	if err := db.Raw("SELECT COUNT(*) FROM river_job WHERE kind = ? AND args->>'run_id' = ?", qRunKind, runID.String()).Scan(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

func qGetRun(t *testing.T, db *gorm.DB, id uuid.UUID) models.AgentRun {
	t.Helper()
	var r models.AgentRun
	if err := db.Where("id = ?", id).Take(&r).Error; err != nil {
		t.Fatal(err)
	}
	return r
}

func TestQStartStoresQueuedAndEnqueues(t *testing.T) {
	e, db := qTestEngine(t, true)
	actor := qTestActor()
	id, err := e.Start(context.Background(), db, StartRequest{
		Agent: "test.agent", Actor: actor, Reason: "company created",
		Input: json.RawMessage(`{"company":"x"}`), Budget: &Budget{MaxTurns: 4},
	})
	if err != nil {
		t.Fatal(err)
	}
	run := qGetRun(t, db, id)
	if run.Status != string(RunQueued) || run.TenantID != actor.TenantID || run.StartedBy != actor.UserID {
		t.Fatalf("run: %+v", run)
	}
	var b Budget
	if err := json.Unmarshal([]byte(run.Budget), &b); err != nil || b.MaxTurns != 4 || b.MaxWall != 10*time.Minute {
		t.Fatalf("budget %s: %v", run.Budget, err)
	}
	if run.Input != `{"company":"x"}` {
		t.Fatalf("input %q", run.Input)
	}
	if n := qJobCount(t, db, id); n != 1 {
		t.Fatalf("jobs: %d", n)
	}
	// enqueueing again is a no-op while the job is live
	q, _ := e.qGet()
	tid, _ := uuid.Parse(actor.TenantID)
	if err := q.qEnqueue(context.Background(), tid, id, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if n := qJobCount(t, db, id); n != 1 {
		t.Fatalf("jobs after duplicate enqueue: %d", n)
	}
}

func TestQStartForbidden(t *testing.T) {
	e, db := qTestEngine(t, false)
	_, err := e.Start(context.Background(), db, StartRequest{Agent: "test.agent", Actor: qTestActor(), Reason: "x"})
	if !errors.Is(err, ErrForbidden) {
		t.Fatalf("got %v, want ErrForbidden", err)
	}
	var n int64
	db.Model(&models.AgentRun{}).Count(&n)
	if n != 0 {
		t.Fatalf("runs stored: %d", n)
	}
}

func TestQCancelQueued(t *testing.T) {
	e, db := qTestEngine(t, true)
	actor := qTestActor()
	ctx := context.Background()
	id, err := e.Start(ctx, db, StartRequest{Agent: "test.agent", Actor: actor, Reason: "x"})
	if err != nil {
		t.Fatal(err)
	}
	other := qTestActor()
	if err := e.Cancel(ctx, db, other, id); !errors.Is(err, ErrRunNotFound) {
		t.Fatalf("other tenant: got %v", err)
	}
	if err := e.Cancel(ctx, db, actor, id); err != nil {
		t.Fatal(err)
	}
	run := qGetRun(t, db, id)
	if run.Status != string(RunCancelled) || run.CancelledBy == nil || *run.CancelledBy != actor.UserID || run.FinishedAt == nil {
		t.Fatalf("run after cancel: %+v", run)
	}
	if err := e.Cancel(ctx, db, actor, id); !errors.Is(err, ErrRunTerminal) {
		t.Fatalf("second cancel: got %v", err)
	}
	if err := e.Cancel(ctx, db, actor, uuid.New()); !errors.Is(err, ErrRunNotFound) {
		t.Fatalf("missing run: got %v", err)
	}
}

func TestQCancelRunningOnlyMarks(t *testing.T) {
	e, db := qTestEngine(t, true)
	actor := qTestActor()
	run := qInsertRun(t, db, actor, RunRunning, 1, time.Now())
	if err := e.Cancel(context.Background(), db, actor, run.ID); err != nil {
		t.Fatal(err)
	}
	got := qGetRun(t, db, run.ID)
	if got.Status != string(RunRunning) || got.CancelledBy == nil {
		t.Fatalf("running run after cancel: %+v", got)
	}
}

func qInsertRun(t *testing.T, db *gorm.DB, actor profiles.Actor, status RunStatus, attempt int, at time.Time) models.AgentRun {
	t.Helper()
	r := models.AgentRun{Agent: "test.agent", Feature: "test", Status: string(status), StartedBy: actor.UserID, Attempt: attempt, Budget: "{}", Spent: "{}"}
	r.TenantID = actor.TenantID
	r.CreatedAt, r.UpdatedAt = at, at
	if status == RunRunning {
		r.StartedAt, r.HeartbeatAt = &at, &at
	}
	if err := db.Create(&r).Error; err != nil {
		t.Fatal(err)
	}
	return r
}

func TestQReaper(t *testing.T) {
	e, db := qTestEngine(t, true)
	actor := qTestActor()
	old := time.Now().Add(-time.Hour)
	stuck := qInsertRun(t, db, actor, RunRunning, 1, old)
	tooMany := qInsertRun(t, db, actor, RunRunning, 3, old)
	db.Model(&models.AgentRun{}).Where("id = ?", tooMany.ID).UpdateColumn("crashes", 2)
	fresh := qInsertRun(t, db, actor, RunRunning, 1, time.Now())
	orphan := qInsertRun(t, db, actor, RunQueued, 0, old)
	newQueued := qInsertRun(t, db, actor, RunQueued, 0, time.Now())
	future := time.Now().Add(time.Hour)
	waitingLater := qInsertRun(t, db, actor, RunWaiting, 1, old)
	db.Model(&models.AgentRun{}).Where("id = ?", waitingLater.ID).Update("next_attempt_at", future)
	waitingDue := qInsertRun(t, db, actor, RunWaiting, 1, old)
	db.Model(&models.AgentRun{}).Where("id = ?", waitingDue.ID).Update("next_attempt_at", old)

	res, err := e.qReap(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Requeued != 1 || res.Failed != 1 {
		t.Fatalf("result %+v", res)
	}
	if r := qGetRun(t, db, stuck.ID); r.Status != string(RunQueued) || qJobCount(t, db, stuck.ID) != 1 {
		t.Fatalf("stuck run: %s, jobs %d", r.Status, qJobCount(t, db, stuck.ID))
	}
	if r := qGetRun(t, db, tooMany.ID); r.Status != string(RunFailed) || r.StopReason != "stuck" || r.FinishedAt == nil {
		t.Fatalf("too many attempts: %+v", r)
	}
	if r := qGetRun(t, db, fresh.ID); r.Status != string(RunRunning) {
		t.Fatalf("fresh run touched: %s", r.Status)
	}
	if qJobCount(t, db, orphan.ID) != 1 {
		t.Fatal("orphan QUEUED run not enqueued")
	}
	if qJobCount(t, db, newQueued.ID) != 0 {
		t.Fatal("new QUEUED run enqueued before RequeueAfter")
	}
	if qJobCount(t, db, waitingLater.ID) != 0 {
		t.Fatal("WAITING run enqueued before NextAttemptAt")
	}
	if qJobCount(t, db, waitingDue.ID) != 1 {
		t.Fatal("due WAITING run not enqueued")
	}

	// a second pass finds live jobs and does nothing more
	res, err = e.qReap(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res.Enqueued != 0 || res.Requeued != 0 || res.Failed != 0 {
		t.Fatalf("second pass %+v", res)
	}
}
