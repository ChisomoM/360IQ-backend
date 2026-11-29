package agents

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"backend/models"
	"backend/modules/profiles"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

func qTestDefBudget() Budget {
	return Budget{MaxTurns: 10, MaxToolCalls: 20, MaxSearches: 5, MaxFetches: 0, MaxTokens: 100000, MaxCostMicroUSD: 500000, MaxWall: 10 * time.Minute}
}

func TestQMergeBudgetNoOverride(t *testing.T) {
	def := qTestDefBudget()
	got, err := qMergeBudget(def, nil)
	if err != nil || got != def {
		t.Fatalf("got %+v, %v; want the definition's budget", got, err)
	}
}

func TestQMergeBudgetLowers(t *testing.T) {
	def := qTestDefBudget()
	got, err := qMergeBudget(def, &Budget{MaxTurns: 3, MaxSearches: 2, MaxFetches: 7, MaxWall: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	want := def
	want.MaxTurns, want.MaxSearches, want.MaxWall = 3, 2, time.Minute
	want.MaxFetches = 7 // definition had no limit, so any positive value lowers it
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestQMergeBudgetEqualIsAllowed(t *testing.T) {
	def := qTestDefBudget()
	if _, err := qMergeBudget(def, &Budget{MaxTurns: def.MaxTurns, MaxWall: def.MaxWall}); err != nil {
		t.Fatalf("equal values should pass: %v", err)
	}
}

func TestQMergeBudgetRejects(t *testing.T) {
	def := qTestDefBudget()
	cases := map[string]Budget{
		"raise turns":    {MaxTurns: 11},
		"raise cost":     {MaxCostMicroUSD: 500001},
		"raise wall":     {MaxWall: time.Hour},
		"raise tools":    {MaxToolCalls: 21},
		"raise tokens":   {MaxTokens: 100001},
		"raise searches": {MaxSearches: 6},
		"negative":       {MaxFetches: -1},
	}
	for name, o := range cases {
		o := o
		_, err := qMergeBudget(def, &o)
		if !errors.Is(err, ErrInvalidStart) {
			t.Errorf("%s: got %v, want ErrInvalidStart", name, err)
		}
	}
}

func TestQMergeBudgetNeedsTurnsAndWall(t *testing.T) {
	if _, err := qMergeBudget(Budget{MaxWall: time.Minute}, nil); !errors.Is(err, ErrInvalidStart) {
		t.Fatalf("missing MaxTurns: got %v", err)
	}
	if _, err := qMergeBudget(Budget{MaxTurns: 1}, nil); !errors.Is(err, ErrInvalidStart) {
		t.Fatalf("missing MaxWall: got %v", err)
	}
	// an override can supply a limit the definition left open
	if _, err := qMergeBudget(Budget{MaxTurns: 1}, &Budget{MaxWall: time.Minute}); err != nil {
		t.Fatalf("override MaxWall: %v", err)
	}
}

func TestQBudgetJSONRoundTrip(t *testing.T) {
	b := qTestDefBudget()
	raw, _ := json.Marshal(b)
	var back Budget
	if err := json.Unmarshal(raw, &back); err != nil || back != b {
		t.Fatalf("round trip: %+v %v", back, err)
	}
}

func qTestActor() profiles.Actor {
	return profiles.Actor{UserID: uuid.New(), TenantID: uuid.NewString()}
}

func TestQValidateStart(t *testing.T) {
	ok := StartRequest{Agent: "a", Actor: qTestActor(), Reason: "company created", Input: json.RawMessage(`{"x":1}`)}
	if _, err := qValidateStart(ok); err != nil {
		t.Fatalf("valid request: %v", err)
	}
	bad := map[string]func(r *StartRequest){
		"no reason":     func(r *StartRequest) { r.Reason = "  " },
		"no user":       func(r *StartRequest) { r.Actor.UserID = uuid.Nil },
		"no tenant":     func(r *StartRequest) { r.Actor.TenantID = "" },
		"tenant format": func(r *StartRequest) { r.Actor.TenantID = "acme" },
		"bad input":     func(r *StartRequest) { r.Input = json.RawMessage(`{`) },
	}
	for name, mut := range bad {
		r := ok
		mut(&r)
		if _, err := qValidateStart(r); !errors.Is(err, ErrInvalidStart) {
			t.Errorf("%s: got %v, want ErrInvalidStart", name, err)
		}
	}
}

func TestQStartUnknownAgentAndNoQueue(t *testing.T) {
	e := &Engine{Registry: NewRegistry()}
	_, err := e.Start(context.Background(), nil, StartRequest{Agent: "missing", Actor: qTestActor(), Reason: "x"})
	if !errors.Is(err, ErrUnknownAgent) {
		t.Fatalf("got %v, want ErrUnknownAgent", err)
	}
	if err := e.Periodic("x", time.Minute, func(context.Context) error { return nil }); !errors.Is(err, errQNoQueue) {
		t.Fatalf("Periodic without a queue: got %v", err)
	}
	if err := e.StartWorkers(context.Background()); !errors.Is(err, errQNoQueue) {
		t.Fatalf("StartWorkers without a queue: got %v", err)
	}
}

func TestQMayCancel(t *testing.T) {
	starter := qTestActor()
	if !qMayCancel(starter, starter.UserID) {
		t.Error("the starter may cancel")
	}
	other := qTestActor()
	other.TenantID = starter.TenantID
	if qMayCancel(other, starter.UserID) {
		t.Error("another user without a loaded record may not cancel")
	}
	for role, want := range map[string]bool{"user": false, "admin": true, "super_admin": true} {
		u := &models.User{RoleSlug: role, IsActive: true}
		u.ID, u.TenantID = other.UserID, other.TenantID
		other.User = u
		if got := qMayCancel(other, starter.UserID); got != want {
			t.Errorf("role %s: got %v, want %v", role, got, want)
		}
	}
	other.User.TenantID = "another-tenant"
	if qMayCancel(other, starter.UserID) {
		t.Error("an admin of another tenant may not cancel")
	}
}

func TestQStartInvalidBeforeDB(t *testing.T) {
	r := NewRegistry()
	if err := r.RegisterAgent(Definition{Name: "a", Feature: "f", Budget: qTestDefBudget()}); err != nil {
		t.Fatal(err)
	}
	e := &Engine{Registry: r}
	_, err := e.Start(context.Background(), nil, StartRequest{Agent: "a", Actor: qTestActor(), Reason: "x", Budget: &Budget{MaxTurns: 99}})
	if !errors.Is(err, ErrInvalidStart) {
		t.Fatalf("got %v, want ErrInvalidStart", err)
	}
}

// TestQOpenQueueConfig checks River accepts the client config and periodic
// registration. The pool connects lazily, so no database is needed.
func TestQOpenQueueConfig(t *testing.T) {
	e := &Engine{Registry: NewRegistry()}
	ctx := context.Background()
	if err := e.OpenQueue(ctx, &gorm.DB{}, QueueConfig{DSN: "postgres://u:p@127.0.0.1:1/none?sslmode=disable&statement_timeout=30000"}); err != nil {
		t.Fatalf("open: %v", err)
	}
	defer e.StopWorkers(ctx)
	if err := e.OpenQueue(ctx, &gorm.DB{}, QueueConfig{DSN: "postgres://u:p@127.0.0.1:1/none"}); err == nil {
		t.Fatal("second OpenQueue should fail")
	}
	fn := func(context.Context) error { return nil }
	if err := e.Periodic("captures.media_sweep", 10*time.Minute, fn); err != nil {
		t.Fatalf("periodic: %v", err)
	}
	if err := e.Periodic("captures.media_sweep", time.Minute, fn); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("duplicate periodic: got %v", err)
	}
	if err := e.Periodic(qReaperName, time.Minute, fn); !errors.Is(err, ErrDuplicate) {
		t.Fatalf("reaper should already be registered: got %v", err)
	}
	q, _ := e.qGet()
	if q.cfg.MaxWorkers != 4 || q.cfg.PerTenantLimit != 2 || q.cfg.MaxConns != 5 {
		t.Fatalf("defaults: %+v", q.cfg)
	}
}

func TestQStatesSQL(t *testing.T) {
	if got := qStatesSQL(); got != "'available','pending','running','retryable','scheduled'" {
		t.Fatalf("got %s", got)
	}
}
