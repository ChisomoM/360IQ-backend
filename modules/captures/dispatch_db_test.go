package captures_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"backend/external/clients"
	"backend/internal/testdb"
	"backend/models"
	"backend/modules/agents"
	"backend/modules/captures"
)

var _ captures.Dispatcher = (*agents.TaskQueue)(nil)

// fakeQueue records what was queued. A key stays pending until done.
type fakeQueue struct {
	mu         sync.Mutex
	keys       []string // every Enqueue, as tenant|key
	pending    map[string]bool
	enqueueErr error
	pendingErr error
}

func (q *fakeQueue) Enqueue(_ context.Context, tenant, key string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.enqueueErr != nil {
		return q.enqueueErr
	}
	q.keys = append(q.keys, tenant+"|"+key)
	q.pending[tenant+"|"+key] = true
	return nil
}

func (q *fakeQueue) Pending(_ context.Context, tenant string, keys []string) ([]string, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.pendingErr != nil {
		return nil, q.pendingErr
	}
	var out []string
	for _, k := range keys {
		if q.pending[tenant+"|"+k] {
			out = append(out, k)
		}
	}
	return out, nil
}

// last is the key of the latest Enqueue.
func (q *fakeQueue) last() string {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.keys) == 0 {
		return ""
	}
	_, k, _ := strings.Cut(q.keys[len(q.keys)-1], "|")
	return k
}

func (q *fakeQueue) count() int { q.mu.Lock(); defer q.mu.Unlock(); return len(q.keys) }

func (q *fakeQueue) done(tenant, key string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	delete(q.pending, tenant+"|"+key)
}

func newQueuedEnv(t *testing.T) (*env, *fakeQueue) {
	e := newEnv(t)
	q := &fakeQueue{pending: map[string]bool{}}
	e.svc.Dispatch = q
	return e, q
}

func (e *env) work(key string, delivery int) {
	e.t.Helper()
	if err := e.svc.ProcessTask(context.Background(), e.db, tenantA, key, delivery); err != nil {
		e.t.Fatal(err)
	}
}

// modelCalls is how many times the fake model or transcriber was called.
func (e *env) modelCalls() int { return len(e.ai.Prompts) + len(e.ai.MediaCalls) }

func (e *env) expect(c *models.Capture, status, code string, attempts int) {
	e.t.Helper()
	got := e.reload(c)
	if got.Status != status || got.AIError != code || got.AIAttempts != attempts {
		e.t.Fatalf("status=%s err=%q attempts=%d, want %s %q %d", got.Status, got.AIError, got.AIAttempts, status, code, attempts)
	}
}

func TestQueuedSubmitReturnsAtOnceAndTheTaskFinishes(t *testing.T) {
	e, q := newQueuedEnv(t)
	c := e.note(e.sales, "Met Chipo Banda at the stand")
	if c.Status != captures.StatusProcessing || e.modelCalls() != 0 {
		t.Fatalf("status=%s calls=%d", c.Status, e.modelCalls())
	}
	key := q.last()
	if q.count() != 1 || key != c.ID.String()+":0" || strings.Contains(key, "Chipo") {
		t.Fatalf("queued: %v", q.keys)
	}
	e.work(key, 1)
	e.expect(c, captures.StatusNeedsReview, "", 1)
	// the same job delivered twice does nothing the second time
	e.work(key, 1)
	e.expect(c, captures.StatusNeedsReview, "", 1)
	if e.modelCalls() != 1 {
		t.Errorf("model calls: %d", e.modelCalls())
	}
}

func TestQueuedDuplicateDeliveryWhileRunningCallsTheModelOnce(t *testing.T) {
	e, q := newQueuedEnv(t)
	c := e.note(e.sales, "met someone")
	started, release := make(chan struct{}), make(chan struct{})
	e.ai.Text = func(string) (string, error) {
		close(started) // a second call would panic here
		<-release
		return `{"fields":[{"key":"person_first_name","value":"One","confidence":0.9}]}`, nil
	}
	done := make(chan error, 1)
	go func() { done <- e.svc.ProcessTask(context.Background(), e.db, tenantA, q.last(), 1) }()
	<-started
	e.work(q.last(), 1)
	e.expect(c, captures.StatusProcessing, "", 1)
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	e.expect(c, captures.StatusNeedsReview, "", 1)
}

func TestQueuedEnqueueFailureLeavesTheCaptureRetryable(t *testing.T) {
	e, q := newQueuedEnv(t)
	q.enqueueErr = errors.New("queue down")
	c := e.note(e.sales, "met someone")
	if c.Status != captures.StatusAIFailed || c.AIError != "interrupted" || c.AIAttempts != 0 || c.RawText != "met someone" {
		t.Fatalf("status=%s err=%s attempts=%d", c.Status, c.AIError, c.AIAttempts)
	}
	out, err := e.svc.Retry(e.db, e.sales, c.ID)
	if err != nil || out.Status != captures.StatusAIFailed || out.AIAttempts != 0 {
		t.Fatalf("a retry while the queue is down: %v %+v", err, out)
	}
	q.enqueueErr = nil
	out, err = e.svc.Retry(e.db, e.sales, c.ID)
	if err != nil || out.Status != captures.StatusProcessing {
		t.Fatalf("retry: %v", err)
	}
	e.work(q.last(), 1)
	e.expect(c, captures.StatusNeedsReview, "", 1)
}

func TestQueuedRepeatedSubmitQueuesAnUnstartedCaptureAgain(t *testing.T) {
	e, q := newQueuedEnv(t)
	in := captures.CreateInput{Method: captures.MethodNote, ClientKey: key(), Text: "met someone"}
	// stored but never queued, as after a restart between the commit and the enqueue
	c, _, err := e.svc.Create(e.db, e.sales, in)
	if err != nil || q.count() != 0 {
		t.Fatal(err)
	}
	again, err := e.svc.Submit(e.db, e.sales, in)
	if err != nil || again.ID != c.ID || again.Status != captures.StatusProcessing || q.last() != c.ID.String()+":0" {
		t.Fatalf("%v %v", err, q.keys)
	}
	// once a run has started, a repeated request queues nothing
	e.work(q.last(), 1)
	if _, err := e.svc.Submit(e.db, e.sales, in); err != nil || q.count() != 1 {
		t.Fatalf("%v %v", err, q.keys)
	}
}

func TestQueuedCaptureWaitingLongIsNotInterrupted(t *testing.T) {
	e, q := newQueuedEnv(t)
	c := e.note(e.sales, "met someone")
	e.now = e.now.Add(3 * time.Hour)
	if _, _, err := e.svc.List(e.db, e.sales, captures.ListInput{}); err != nil {
		t.Fatal(err)
	}
	e.expect(c, captures.StatusProcessing, "", 0)
	// the queue cannot be asked: unknown is not interrupted
	q.pendingErr = errors.New("queue down")
	q.done(tenantA, q.last())
	e.svc.Count(e.db, e.sales)
	e.expect(c, captures.StatusProcessing, "", 0)
	if _, err := e.svc.Retry(e.db, e.sales, c.ID); !errors.Is(err, captures.ErrConflict) {
		t.Fatalf("retry while queued: %v", err)
	}
	// no job at all: interrupted
	q.pendingErr = nil
	e.svc.Count(e.db, e.sales)
	e.expect(c, captures.StatusAIFailed, "interrupted", 0)
}

func TestQueuedRunningJobKeepsTheCaptureProcessing(t *testing.T) {
	e, q := newQueuedEnv(t)
	c := e.note(e.sales, "met someone")
	key := q.last()
	// a run took attempt 1 and its job is still live under the key made at 0 attempts
	e.db.Model(&models.Capture{}).Where("id = ?", c.ID).Update("ai_attempts", 1)
	e.now = e.now.Add(time.Hour)
	e.svc.Count(e.db, e.sales)
	e.expect(c, captures.StatusProcessing, "", 1)
	q.done(tenantA, key)
	e.svc.Count(e.db, e.sales)
	e.expect(c, captures.StatusAIFailed, "interrupted", 1)
}

func TestQueuedRedeliveryTakesOverFromADeadRun(t *testing.T) {
	e, q := newQueuedEnv(t)
	c := e.note(e.sales, "met someone")
	// the process died after claiming
	e.db.Model(&models.Capture{}).Where("id = ?", c.ID).Update("ai_attempts", 1)
	e.work(q.last(), 1) // a duplicate of the first delivery may not take over
	e.expect(c, captures.StatusProcessing, "", 1)
	e.work(q.last(), 2)
	e.expect(c, captures.StatusNeedsReview, "", 2)
}

func TestQueuedOldJobAndNewRetryRunOnce(t *testing.T) {
	e, q := newQueuedEnv(t)
	c := e.note(e.sales, "met someone")
	oldKey := q.last()
	e.db.Model(&models.Capture{}).Where("id = ?", c.ID).Update("ai_attempts", 1) // died mid-run
	q.done(tenantA, oldKey)
	e.now = e.now.Add(time.Hour)
	if _, err := e.svc.Retry(e.db, e.sales, c.ID); err != nil {
		t.Fatal(err)
	}
	if q.last() != c.ID.String()+":1" {
		t.Fatalf("a retry needs a new key: %s", q.last())
	}
	e.work(q.last(), 1)
	e.work(oldKey, 2) // the dead job is rescued late
	e.expect(c, captures.StatusNeedsReview, "", 2)
	if e.modelCalls() != 1 {
		t.Errorf("model calls: %d", e.modelCalls())
	}
}

func TestQueuedShutdownGivesTheAttemptBack(t *testing.T) {
	e, q := newQueuedEnv(t)
	c := e.voice(e.sales)
	ctx, cancel := context.WithCancel(context.Background())
	e.ai.Text = func(string) (string, error) {
		cancel() // the workers stop while the model is working
		return "", context.Canceled
	}
	if err := e.svc.ProcessTask(ctx, e.db, tenantA, q.last(), 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled so the job is delivered again, got %v", err)
	}
	e.expect(c, captures.StatusProcessing, "", 0)
	transcriptions := len(e.ai.MediaCalls)
	e.ai.Text = func(string) (string, error) { return voiceFieldsJSON, nil }
	e.work(q.last(), 1)
	e.expect(c, captures.StatusNeedsReview, "", 1)
	if len(e.ai.MediaCalls) != transcriptions {
		t.Error("the stored transcript must be reused")
	}
}

func TestQueuedAttemptLimit(t *testing.T) {
	e, q := newQueuedEnv(t)
	e.ai.Text = func(string) (string, error) { return "", errors.New("down") }
	c := e.note(e.sales, "met someone")
	for i := 1; i <= 5; i++ {
		e.work(q.last(), 1)
		e.expect(c, captures.StatusAIFailed, "provider_error", i)
		if i < 5 {
			if _, err := e.svc.Retry(e.db, e.sales, c.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := e.svc.Retry(e.db, e.sales, c.ID); !errors.Is(err, captures.ErrConflict) {
		t.Fatalf("sixth attempt: %v", err)
	}
	// a run that dies on the last attempt ends the capture instead of repeating
	e.db.Model(&models.Capture{}).Where("id = ?", c.ID).Update("status", captures.StatusProcessing)
	calls := e.modelCalls()
	e.work(c.ID.String()+":4", 1) // a duplicate of the live delivery leaves it alone
	e.expect(c, captures.StatusProcessing, "provider_error", 5)
	e.work(c.ID.String()+":4", 2)
	e.expect(c, captures.StatusAIFailed, "interrupted", 5)
	if e.modelCalls() != calls {
		t.Error("no model call beyond the limit")
	}
}

func TestQueuedRejectWhileWaiting(t *testing.T) {
	e, q := newQueuedEnv(t)
	c := e.card(e.sales)
	if err := e.svc.Reject(e.db, e.sales, c.ID); err != nil {
		t.Fatal(err)
	}
	e.work(q.last(), 1)
	e.expect(c, captures.StatusRejected, "", 0)
	if e.modelCalls() != 0 || e.store.Count() != 0 {
		t.Errorf("calls=%d files=%d", e.modelCalls(), e.store.Count())
	}
}

func TestQueuedTaskIgnoresOtherTenantsAndBadKeys(t *testing.T) {
	e, q := newQueuedEnv(t)
	c := e.note(e.sales, "met someone")
	if err := e.svc.ProcessTask(context.Background(), e.db, tenantB, q.last(), 1); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "nonsense", c.ID.String(), c.ID.String() + ":-1"} {
		e.work(bad, 1)
	}
	e.expect(c, captures.StatusProcessing, "", 0)
	if e.modelCalls() != 0 {
		t.Error("nothing should have run")
	}
}

func TestQueuedWithoutAModelFailsAtOnce(t *testing.T) {
	e, q := newQueuedEnv(t)
	e.svc.LLM = nil
	c := e.note(e.sales, "met someone")
	if c.Status != captures.StatusAIFailed || c.AIError != "not_configured" || q.count() != 0 {
		t.Fatalf("status=%s err=%s queued=%d", c.Status, c.AIError, q.count())
	}
}

func TestQueuedTypedTranscriptIsReadInTheBackground(t *testing.T) {
	e, q := newQueuedEnv(t)
	e.ai.Media = func(clients.MediaRequest) (string, error) { return "", errors.New("down") }
	c := e.voice(e.sales)
	e.work(q.last(), 1)
	e.expect(c, captures.StatusAIFailed, "provider_error", 1)
	out, err := e.svc.SetTranscript(e.db, e.sales, c.ID, "Met Tendai Zulu\nNeeds 5 pumps")
	if err != nil || out.Status != captures.StatusProcessing || q.last() != c.ID.String()+":1" {
		t.Fatalf("%v %v", err, q.keys)
	}
	e.work(q.last(), 1)
	e.expect(c, captures.StatusNeedsReview, "", 2)
}

// The real queue end to end, with a tenant id that is not a UUID.
func TestCapturesOnTheRealQueue(t *testing.T) {
	e := newEnv(t)
	var schema string
	if err := e.db.Raw("SELECT current_schema()").Scan(&schema).Error; err != nil {
		t.Fatal(err)
	}
	dsn := testdb.URL(t)
	sep := "?"
	if strings.Contains(dsn, "?") {
		sep = "&"
	}
	dsn += sep + "search_path=" + schema
	ctx := context.Background()
	if err := agents.Migrate(ctx, e.db, dsn); err != nil {
		t.Fatal(err)
	}
	engine := &agents.Engine{Registry: agents.NewRegistry()}
	if err := engine.OpenQueue(ctx, e.db, agents.QueueConfig{DSN: dsn}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = engine.StopWorkers(context.Background()) })
	if err := engine.HandleTask(captures.TaskName, agents.TaskOptions{}, func(ctx context.Context, task agents.Task) error {
		return e.svc.ProcessTask(ctx, e.db, task.TenantID, task.Key, task.Delivery)
	}); err != nil {
		t.Fatal(err)
	}
	e.svc.Dispatch = engine.TaskQueue(captures.TaskName)

	c := e.note(e.sales, "Met Chipo Banda at the stand")
	if c.Status != captures.StatusProcessing {
		t.Fatalf("status=%s err=%s", c.Status, c.AIError)
	}
	// waiting in a queue nobody works, longer than staleProcessing
	e.svc.Now = func() time.Time { return e.now.Add(time.Hour) }
	e.svc.Count(e.db, e.sales)
	e.expect(c, captures.StatusProcessing, "", 0)
	e.svc.Now = func() time.Time { return e.now }

	if err := engine.StartWorkers(ctx); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for e.reload(c).Status == captures.StatusProcessing {
		if time.Now().After(deadline) {
			t.Fatal("the queue never read the capture")
		}
		time.Sleep(100 * time.Millisecond)
	}
	e.expect(c, captures.StatusNeedsReview, "", 1)
	var args string
	if err := e.db.Raw("SELECT args::text FROM river_job WHERE kind = 'background_task'").Scan(&args).Error; err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(args, c.ID.String()) || strings.Contains(args, "Chipo") {
		t.Errorf("job arguments: %s", args)
	}
}
