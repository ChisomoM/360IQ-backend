package agents

import (
	"testing"
	"time"
)

func TestRBudgetTurn(t *testing.T) {
	b := Budget{MaxTurns: 2, MaxWall: time.Minute}
	if r := rCheckTurn(b, Spent{Turns: 1}); r != "" {
		t.Fatalf("turn 2 of 2 should pass, got %q", r)
	}
	if r := rCheckTurn(b, Spent{Turns: 2}); r != rStopTurns {
		t.Fatalf("want %q, got %q", rStopTurns, r)
	}
}

func TestRBudgetRunLimits(t *testing.T) {
	b := Budget{MaxTurns: 10, MaxWall: time.Second, MaxTokens: 100, MaxCostMicroUSD: 50}
	cases := []struct {
		s    Spent
		want string
	}{
		{Spent{}, ""},
		{Spent{Tokens: 100}, rStopTokens},
		{Spent{CostMicroUSD: 50}, rStopCost},
		{Spent{WallMillis: 1000}, rStopWall},
	}
	for _, c := range cases {
		if got := rCheckTurn(b, c.s); got != c.want {
			t.Errorf("spent %+v: want %q, got %q", c.s, c.want, got)
		}
		if got := rCheckTool(b, c.s); got != c.want {
			t.Errorf("tool, spent %+v: want %q, got %q", c.s, c.want, got)
		}
	}
}

func TestRBudgetToolCalls(t *testing.T) {
	b := Budget{MaxTurns: 10, MaxWall: time.Minute, MaxToolCalls: 3}
	if r := rCheckTool(b, Spent{ToolCalls: 2}); r != "" {
		t.Fatalf("want pass, got %q", r)
	}
	if r := rCheckTool(b, Spent{ToolCalls: 3}); r != rStopToolCalls {
		t.Fatalf("want %q, got %q", rStopToolCalls, r)
	}
	// zero means no limit
	if r := rCheckTool(Budget{MaxTurns: 1, MaxWall: time.Minute}, Spent{ToolCalls: 1000}); r != "" {
		t.Fatalf("no tool limit: got %q", r)
	}
}

func TestRBudgetDefaultsForRequiredFields(t *testing.T) {
	if r := rCheckTurn(Budget{}, Spent{Turns: rDefaultMaxTurns}); r != rStopTurns {
		t.Fatalf("zero MaxTurns should use the default, got %q", r)
	}
	if r := rCheckTurn(Budget{}, Spent{WallMillis: rDefaultMaxWall.Milliseconds()}); r != rStopWall {
		t.Fatalf("zero MaxWall should use the default, got %q", r)
	}
}

func TestRRemainingUses(t *testing.T) {
	b := Budget{MaxSearches: 5, MaxFetches: 2}
	if n := rRemainingSearches(b, Spent{Searches: 3}); n != 2 {
		t.Fatalf("searches: want 2, got %d", n)
	}
	if n := rRemainingFetches(b, Spent{Fetches: 4}); n != 0 {
		t.Fatalf("fetches over budget: want 0, got %d", n)
	}
	if n := rRemainingSearches(Budget{}, Spent{Searches: 100}); n != rWebUsesPerTurn {
		t.Fatalf("no run limit: want per-turn cap %d, got %d", rWebUsesPerTurn, n)
	}
}

func TestRBackoff(t *testing.T) {
	if d := rBackoff(1); d != 30*time.Second {
		t.Fatalf("attempt 1: %v", d)
	}
	if d := rBackoff(2); d != time.Minute {
		t.Fatalf("attempt 2: %v", d)
	}
	if d := rBackoff(50); d != 15*time.Minute {
		t.Fatalf("cap: %v", d)
	}
	if !rIsBudgetStop(rStopCost) || rIsBudgetStop(rStopRefusal) {
		t.Fatal("rIsBudgetStop")
	}
}
