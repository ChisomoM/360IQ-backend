// Package llmtest is a scripted fake of llm.Client. Tests push the responses
// they want the "model" to give, run the code under test, then inspect the
// recorded requests.
package llmtest

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"backend/internal/llm"
)

type scriptedTurn struct {
	resp *llm.TurnResponse
	err  error
}

type scriptedUpload struct {
	id  string
	err error
}

// Fake implements llm.Client. The zero value is ready to use and reports
// Configured() == true. It is safe for concurrent use.
type Fake struct {
	// Ledger, when set, receives one Record per Turn and per UploadFile,
	// like the real adapter.
	Ledger llm.Ledger

	mu            sync.Mutex
	turns         []scriptedTurn
	uploadScript  []scriptedUpload
	requests      []llm.TurnRequest
	uploads       []llm.FileUpload
	uploadCounter int
	notConfigured bool
}

var _ llm.Client = (*Fake)(nil)

// New returns an empty Fake.
func New() *Fake { return &Fake{} }

// Push scripts the next Turn result. Exactly one of resp or err should be set.
func (f *Fake) Push(resp *llm.TurnResponse, err error) *Fake {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.turns = append(f.turns, scriptedTurn{resp: resp, err: err})
	return f
}

// PushResponses scripts several successful turns in order.
func (f *Fake) PushResponses(resps ...*llm.TurnResponse) *Fake {
	for _, r := range resps {
		f.Push(r, nil)
	}
	return f
}

// PushError scripts a failed turn with the given kind.
func (f *Fake) PushError(kind llm.ErrorKind, err error) *Fake {
	return f.Push(nil, &llm.Error{Kind: kind, Err: err})
}

// PushUpload scripts the next UploadFile result. Unscripted uploads return
// "file_1", "file_2", ... in call order.
func (f *Fake) PushUpload(id string, err error) *Fake {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.uploadScript = append(f.uploadScript, scriptedUpload{id: id, err: err})
	return f
}

// SetConfigured sets what Configured reports (default true).
func (f *Fake) SetConfigured(ok bool) *Fake {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.notConfigured = !ok
	return f
}

// Requests returns a copy of every TurnRequest received, in order.
func (f *Fake) Requests() []llm.TurnRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]llm.TurnRequest(nil), f.requests...)
}

// Uploads returns a copy of every FileUpload received, in order.
func (f *Fake) Uploads() []llm.FileUpload {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]llm.FileUpload(nil), f.uploads...)
}

// Remaining reports how many scripted turns have not been consumed.
func (f *Fake) Remaining() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.turns)
}

// Configured implements llm.Client.
func (f *Fake) Configured() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.notConfigured
}

// Turn implements llm.Client.
func (f *Fake) Turn(ctx context.Context, req llm.TurnRequest) (*llm.TurnResponse, error) {
	req.Meta = llm.ScopeMeta(ctx, req.Meta)
	f.mu.Lock()
	f.requests = append(f.requests, req)
	var next scriptedTurn
	have := len(f.turns) > 0
	if have {
		next = f.turns[0]
		f.turns = f.turns[1:]
	}
	n := len(f.requests)
	f.mu.Unlock()

	if !have {
		err := &llm.Error{
			Kind: llm.KindFatal,
			Err:  fmt.Errorf("llmtest: script ran out: Turn call %d has no scripted response", n),
		}
		f.record(ctx, req.Meta, req.Model, nil, err)
		return nil, err
	}
	if next.err != nil {
		f.record(ctx, req.Meta, req.Model, nil, next.err)
		return nil, next.err
	}
	if next.resp == nil {
		err := &llm.Error{Kind: llm.KindFatal, Err: errors.New("llmtest: scripted turn has neither response nor error")}
		f.record(ctx, req.Meta, req.Model, nil, err)
		return nil, err
	}
	llm.ScopeAdd(ctx, next.resp.Usage)
	f.record(ctx, req.Meta, req.Model, next.resp, nil)
	return next.resp, nil
}

// UploadFile implements llm.Client.
func (f *Fake) UploadFile(ctx context.Context, up llm.FileUpload) (string, error) {
	f.mu.Lock()
	f.uploads = append(f.uploads, up)
	f.uploadCounter++
	id := fmt.Sprintf("file_%d", f.uploadCounter)
	var scriptedErr error
	if len(f.uploadScript) > 0 {
		s := f.uploadScript[0]
		f.uploadScript = f.uploadScript[1:]
		if s.id != "" {
			id = s.id
		}
		scriptedErr = s.err
	}
	f.mu.Unlock()

	f.record(ctx, llm.ScopeMeta(ctx, up.Meta), "", nil, scriptedErr)
	if scriptedErr != nil {
		return "", scriptedErr
	}
	return id, nil
}

func (f *Fake) record(ctx context.Context, meta llm.CallMeta, reqModel string, resp *llm.TurnResponse, err error) {
	if f.Ledger == nil {
		return
	}
	rec := llm.CallRecord{
		Meta:      meta,
		Model:     reqModel,
		ErrorKind: llm.KindOf(err),
		At:        time.Now(),
	}
	if resp != nil {
		rec.Model = resp.Model
		rec.FellBack = resp.FellBack
		rec.Usage = resp.Usage
		rec.Duration = resp.Duration
	}
	f.Ledger.Record(ctx, rec)
}
