package captures

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"backend/external/clients"
)

// FakeAI is an AI client for tests. It never calls a provider.
type FakeAI struct {
	mu         sync.Mutex
	Text       func(prompt string) (string, error)
	Media      func(req clients.MediaRequest) (string, error)
	Prompts    []string // every text prompt received
	MediaCalls []clients.MediaRequest
}

// Complete implements the text interface.
func (f *FakeAI) Complete(_ context.Context, prompt string) (string, error) {
	f.mu.Lock()
	f.Prompts = append(f.Prompts, prompt)
	fn := f.Text
	f.mu.Unlock()
	if fn == nil {
		return "", errors.New("fake: no text handler")
	}
	return fn(prompt)
}

// GenerateFromMedia implements the media interface.
func (f *FakeAI) GenerateFromMedia(_ context.Context, req clients.MediaRequest) (string, error) {
	f.mu.Lock()
	f.MediaCalls = append(f.MediaCalls, req)
	fn := f.Media
	f.mu.Unlock()
	if fn == nil {
		return "", errors.New("fake: no media handler")
	}
	return fn(req)
}

// MemoryStore is an in-memory BlobStore for tests, with failure switches.
type MemoryStore struct {
	mu           sync.Mutex
	Files        map[string][]byte
	Modified     map[string]time.Time
	PutErr       error
	DeleteErr    error // Delete fails
	KeepOnDelete bool  // Delete reports success but the file stays (checks that deletion is verified)
}

// NewMemoryStore returns an empty store.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{Files: map[string][]byte{}, Modified: map[string]time.Time{}}
}

func (m *MemoryStore) Put(_ context.Context, key, _ string, data []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.PutErr != nil {
		return m.PutErr
	}
	m.Files[key] = append([]byte(nil), data...)
	m.Modified[key] = time.Now().UTC()
	return nil
}

func (m *MemoryStore) Get(_ context.Context, key string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.Files[key]
	if !ok {
		return nil, ErrBlobMissing
	}
	return append([]byte(nil), b...), nil
}

func (m *MemoryStore) Delete(_ context.Context, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.DeleteErr != nil {
		return m.DeleteErr
	}
	if !m.KeepOnDelete {
		delete(m.Files, key)
	}
	return nil
}

func (m *MemoryStore) Exists(_ context.Context, key string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.Files[key]
	return ok, nil
}

// Count is the number of stored files.
func (m *MemoryStore) Count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.Files)
}

// List implements BlobLister.
func (m *MemoryStore) List(_ context.Context, prefix string) ([]BlobInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []BlobInfo
	for k := range m.Files {
		if strings.HasPrefix(k, prefix) {
			out = append(out, BlobInfo{Key: k, Modified: m.Modified[k]})
		}
	}
	return out, nil
}
