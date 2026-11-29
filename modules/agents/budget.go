package agents

import "time"

// Stop reasons stored in models.AgentRun.StopReason. A run stopped by the model
// itself may also hold the model's stop reason, e.g. "max_tokens".
const (
	StopDone                = "done"
	StopBudgetTurns         = "budget_turns"
	StopBudgetToolCalls     = "budget_tool_calls"
	StopBudgetTokens        = "budget_tokens"
	StopBudgetCost          = "budget_cost"
	StopBudgetWall          = "budget_wall"
	StopCancelled           = "cancelled"
	StopUnknownAgent        = "unknown_agent"
	StopForbidden           = "forbidden"
	StopRefusal             = "refusal"
	StopNotConfigured       = "not_configured"
	StopError               = "error"
	StopStuck               = "stuck"                // the worker died or hung too many times
	StopProviderUnavailable = "provider_unavailable" // waited out too many provider failures
)

// rMaxWaitAttempts is how many times a run may resume after a provider failure
// before it gives up. With the 15 minute backoff ceiling that is about a day.
const rMaxWaitAttempts = 100

// Defaults applied when a stored budget leaves a required field at zero.
const (
	rDefaultMaxTurns = 20
	rDefaultMaxWall  = 15 * time.Minute
	// rWebUsesPerTurn caps max_uses on one turn when the run has no search or
	// fetch limit of its own (zero means no run limit), so one turn cannot
	// search without bound.
	rWebUsesPerTurn int64 = 5
)

// rEffectiveBudget fills the required fields that are zero.
func rEffectiveBudget(b Budget) Budget {
	if b.MaxTurns <= 0 {
		b.MaxTurns = rDefaultMaxTurns
	}
	if b.MaxWall <= 0 {
		b.MaxWall = rDefaultMaxWall
	}
	return b
}

// rIsBudgetStop reports whether a stop reason is a budget stop.
func rIsBudgetStop(reason string) bool {
	switch reason {
	case StopBudgetTurns, StopBudgetToolCalls, StopBudgetTokens, StopBudgetCost, StopBudgetWall:
		return true
	}
	return false
}

// rCheckRun checks the limits that apply to any next step: tokens, cost and
// wall time. It returns the stop reason, or "" when the run may go on.
func rCheckRun(b Budget, s Spent) string {
	b = rEffectiveBudget(b)
	switch {
	case b.MaxTokens > 0 && s.Tokens >= b.MaxTokens:
		return StopBudgetTokens
	case b.MaxCostMicroUSD > 0 && s.CostMicroUSD >= b.MaxCostMicroUSD:
		return StopBudgetCost
	case s.WallMillis >= b.MaxWall.Milliseconds():
		return StopBudgetWall
	}
	return ""
}

// rCheckTurn checks the budget before a model call.
func rCheckTurn(b Budget, s Spent) string {
	if r := rCheckRun(b, s); r != "" {
		return r
	}
	if s.Turns >= rEffectiveBudget(b).MaxTurns {
		return StopBudgetTurns
	}
	return ""
}

// rCheckTool checks the budget before a client tool call.
func rCheckTool(b Budget, s Spent) string {
	if r := rCheckRun(b, s); r != "" {
		return r
	}
	if b.MaxToolCalls > 0 && s.ToolCalls >= b.MaxToolCalls {
		return StopBudgetToolCalls
	}
	return ""
}

// rRemainingUses is the max_uses to pass for one turn of a server web tool.
// A zero run limit means no run limit, capped per turn by rWebUsesPerTurn.
func rRemainingUses(max, used int64) int64 {
	if max <= 0 {
		return rWebUsesPerTurn
	}
	if used >= max {
		return 0
	}
	return max - used
}

// rRemainingSearches is the web_search max_uses for the next turn.
func rRemainingSearches(b Budget, s Spent) int64 { return rRemainingUses(b.MaxSearches, s.Searches) }

// rRemainingFetches is the web_fetch max_uses for the next turn.
func rRemainingFetches(b Budget, s Spent) int64 { return rRemainingUses(b.MaxFetches, s.Fetches) }

// rBackoff is the wait before a retry after a retryable provider error. It
// doubles with each attempt from 30 seconds and is capped at 15 minutes.
func rBackoff(attempt int) time.Duration {
	const base, ceiling = 30 * time.Second, 15 * time.Minute
	if attempt < 1 {
		attempt = 1
	}
	d := base
	for i := 1; i < attempt; i++ {
		d *= 2
		if d >= ceiling {
			return ceiling
		}
	}
	return d
}
