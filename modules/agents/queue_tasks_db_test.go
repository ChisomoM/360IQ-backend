package agents

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/riverqueue/river/rivertype"
	"gorm.io/gorm"
)

const qTestTask = "test.task"

// qTestTenant is deliberately not a UUID: local development uses such ids.
const qTestTenant = "tenant-dev"

type qTaskJob struct {
	State   string
	Attempt int
}

func qTaskJobs(t *testing.T, db *gorm.DB, tenant, key string) []qTaskJob {
	t.Helper()
	var out []qTaskJob
	if err := db.Raw("SELECT state, attempt FROM river_job WHERE kind = ? AND args->>'tenant_id' = ? AND args->>'key' = ? ORDER BY id",
		qTaskKind, tenant, key).Scan(&out).Error; err != nil {
		t.Fatal(err)
	}
	return out
}

func qWaitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestQTaskRegistrationAndUniqueness(t *testing.T) {
	e, db := qTestEngine(t, true)
	ctx := context.Background()
	nop := func(context.Context, Task) error { return nil }
	if err := e.EnqueueTask(ctx, qTestTask, qTestTenant, "k"); err == nil {
		t.Fatal("an unregistered task was queued")
	}
	if err := e.HandleTask(qTestTask, TaskOptions{}, nop); err != nil {
		t.Fatal(err)
	}
	if err := e.HandleTask(qTestTask, TaskOptions{}, nop); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("duplicate: %v", err)
	}
	if err := e.EnqueueTask(ctx, qTestTask, "", "k"); err == nil {
		t.Fatal("a task without a tenant was queued")
	}
	q := e.TaskQueue(qTestTask)
	for _, tenant := range []string{qTestTenant, qTestTenant, "other-tenant"} {
		if err := q.Enqueue(ctx, tenant, "k"); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(qTaskJobs(t, db, qTestTenant, "k")); n != 1 {
		t.Fatalf("jobs for one tenant and key: %d", n)
	}
	if n := len(qTaskJobs(t, db, "other-tenant", "k")); n != 1 {
		t.Fatalf("jobs for the other tenant: %d", n)
	}
	got, err := q.Pending(ctx, qTestTenant, []string{"k", "absent"})
	if err != nil || len(got) != 1 || got[0] != "k" {
		t.Fatalf("pending: %v %v", got, err)
	}
	// waiting a long time is still waiting
	if err := db.Exec("UPDATE river_job SET created_at = now() - interval '2 hours', scheduled_at = now() - interval '2 hours' WHERE kind = ?", qTaskKind).Error; err != nil {
		t.Fatal(err)
	}
	if got, err := q.Pending(ctx, qTestTenant, []string{"k"}); err != nil || len(got) != 1 {
		t.Fatalf("old waiting job: %v %v", got, err)
	}
}

func TestQTaskDeadRunningJobDoesNotBlock(t *testing.T) {
	e, db := qTestEngine(t, true)
	ctx := context.Background()
	if err := e.HandleTask(qTestTask, TaskOptions{Timeout: time.Minute}, func(context.Context, Task) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := e.EnqueueTask(ctx, qTestTask, qTestTenant, "k"); err != nil {
		t.Fatal(err)
	}
	// running since just now: live
	if err := db.Exec("UPDATE river_job SET state = 'running', attempt = 1, attempted_at = now() WHERE kind = ?", qTaskKind).Error; err != nil {
		t.Fatal(err)
	}
	if got, err := e.PendingTasks(ctx, qTestTask, qTestTenant, []string{"k"}); err != nil || len(got) != 1 {
		t.Fatalf("running job: %v %v", got, err)
	}
	if err := e.EnqueueTask(ctx, qTestTask, qTestTenant, "k"); err != nil {
		t.Fatal(err)
	}
	if n := len(qTaskJobs(t, db, qTestTenant, "k")); n != 1 {
		t.Fatalf("a running job must block a second one: %d", n)
	}
	// running for longer than timeout plus margin: the process died
	if err := db.Exec("UPDATE river_job SET attempted_at = now() - interval '10 minutes' WHERE kind = ?", qTaskKind).Error; err != nil {
		t.Fatal(err)
	}
	if got, err := e.PendingTasks(ctx, qTestTask, qTestTenant, []string{"k"}); err != nil || len(got) != 0 {
		t.Fatalf("dead job: %v %v", got, err)
	}
	if err := e.EnqueueTask(ctx, qTestTask, qTestTenant, "k"); err != nil {
		t.Fatal(err)
	}
	jobs := qTaskJobs(t, db, qTestTenant, "k")
	if len(jobs) != 2 || jobs[0].State != string(rivertype.JobStateDiscarded) || jobs[1].State != string(rivertype.JobStateAvailable) {
		t.Fatalf("jobs: %+v", jobs)
	}
}

func TestQTaskWorkedAndRedelivered(t *testing.T) {
	e, db := qTestEngine(t, true)
	ctx := context.Background()
	got := make(chan Task, 10)
	if err := e.HandleTask(qTestTask, TaskOptions{}, func(_ context.Context, task Task) error {
		got <- task
		if task.Delivery == 1 {
			return errors.New("try again")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := e.StartWorkers(ctx); err != nil {
		t.Fatal(err)
	}
	if err := e.HandleTask("late", TaskOptions{}, func(context.Context, Task) error { return nil }); err == nil {
		t.Fatal("registering after StartWorkers must fail")
	}
	if err := e.EnqueueTask(ctx, qTestTask, qTestTenant, "k"); err != nil {
		t.Fatal(err)
	}
	for want := 1; want <= 2; want++ {
		select {
		case task := <-got:
			if task != (Task{Name: qTestTask, TenantID: qTestTenant, Key: "k", Delivery: want}) {
				t.Fatalf("delivery %d: %+v", want, task)
			}
		case <-time.After(30 * time.Second):
			t.Fatalf("delivery %d never came", want)
		}
	}
	qWaitFor(t, "completion", func() bool {
		j := qTaskJobs(t, db, qTestTenant, "k")
		return len(j) == 1 && j[0].State == string(rivertype.JobStateCompleted)
	})
	// a finished job does not block the same key
	if err := e.EnqueueTask(ctx, qTestTask, qTestTenant, "k"); err != nil {
		t.Fatal(err)
	}
	if n := len(qTaskJobs(t, db, qTestTenant, "k")); n != 2 {
		t.Fatalf("jobs: %d", n)
	}
}

// Shutdown cancels the handler's context with context.Canceled and the job comes
// back with the same delivery number.
func TestQTaskInterruptedByShutdown(t *testing.T) {
	e, db := qTestEngine(t, true)
	ctx := context.Background()
	started := make(chan struct{})
	ended := make(chan error, 1)
	if err := e.HandleTask(qTestTask, TaskOptions{}, func(ctx context.Context, _ Task) error {
		close(started)
		<-ctx.Done()
		ended <- ctx.Err()
		return ctx.Err()
	}); err != nil {
		t.Fatal(err)
	}
	if err := e.StartWorkers(ctx); err != nil {
		t.Fatal(err)
	}
	if err := e.EnqueueTask(ctx, qTestTask, qTestTenant, "k"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(30 * time.Second):
		t.Fatal("never started")
	}
	stop, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	_ = e.StopWorkers(stop)
	select {
	case err := <-ended:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("handler context: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("handler was not cancelled")
	}
	qWaitFor(t, "the job to be available again", func() bool {
		j := qTaskJobs(t, db, qTestTenant, "k")
		return len(j) == 1 && j[0].State == string(rivertype.JobStateAvailable) && j[0].Attempt == 0
	})
}
