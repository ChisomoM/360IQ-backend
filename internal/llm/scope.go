package llm

import (
	"context"
	"sync"

	"github.com/google/uuid"
)

// RunScope attributes the model calls made further down a call chain, for
// example inside an agent tool that reads a scanned page, to one agent run and
// totals what they used. Clients apply it to every Turn and UploadFile whose
// context carries it.
type RunScope struct {
	runID uuid.UUID

	mu    sync.Mutex
	usage Usage
}

type runScopeKey struct{}

// WithRunScope returns a context whose model calls belong to runID.
func WithRunScope(ctx context.Context, runID uuid.UUID) (context.Context, *RunScope) {
	s := &RunScope{runID: runID}
	return context.WithValue(ctx, runScopeKey{}, s), s
}

// Usage is the total of the calls made in this scope so far.
func (s *RunScope) Usage() Usage {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.usage
}

// ScopeMeta fills the run id from the context's scope. A run id already set on
// the call wins.
func ScopeMeta(ctx context.Context, m CallMeta) CallMeta {
	if s, ok := ctx.Value(runScopeKey{}).(*RunScope); ok && m.RunID == nil {
		id := s.runID
		m.RunID = &id
	}
	return m
}

// ScopeAdd adds one call's usage to the context's scope, if it has one.
// Client implementations call it once per Turn.
func ScopeAdd(ctx context.Context, u Usage) {
	s, ok := ctx.Value(runScopeKey{}).(*RunScope)
	if !ok {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.usage.InputTokens += u.InputTokens
	s.usage.OutputTokens += u.OutputTokens
	s.usage.CacheReadTokens += u.CacheReadTokens
	s.usage.CacheWriteTokens += u.CacheWriteTokens
	s.usage.WebSearches += u.WebSearches
	s.usage.WebFetches += u.WebFetches
	s.usage.CostMicroUSD += u.CostMicroUSD
}
