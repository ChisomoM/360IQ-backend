package captures

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"backend/external/clients"
	"backend/internal/llm"
	"backend/internal/llm/llmtest"
	"backend/internal/stt"
)

// FakeAI is a scripted stand-in for both model dependencies, for tests that do
// not care about the exact request: it is an llm.Client (a request with an image
// goes to Media, any other request goes to Text) and an stt.Transcriber (the
// recording goes to Media, which answers with a {"segments":[...]} JSON). It
// never calls a provider. Tests of the request itself use llmtest.Fake.
type FakeAI struct {
	mu         sync.Mutex
	Text       func(prompt string) (string, error)
	Media      func(req clients.MediaRequest) (string, error)
	Prompts    []string // every text prompt received
	MediaCalls []clients.MediaRequest
}

var (
	_ llm.Client      = (*FakeAI)(nil)
	_ stt.Transcriber = (*FakeAI)(nil)
)

// Configured implements llm.Client.
func (f *FakeAI) Configured() bool { return true }

// Available implements stt.Transcriber.
func (f *FakeAI) Available() bool { return true }

// UploadFile implements llm.Client; captures never upload files.
func (f *FakeAI) UploadFile(context.Context, llm.FileUpload) (string, error) {
	return "", errors.New("fake: uploads are not supported")
}

// Turn implements llm.Client.
func (f *FakeAI) Turn(_ context.Context, req llm.TurnRequest) (*llm.TurnResponse, error) {
	var text strings.Builder
	var image []byte
	mime := ""
	for _, m := range req.Messages {
		if m.OfUser == nil {
			continue
		}
		for _, b := range m.OfUser.Content {
			if b.OfText != nil {
				text.WriteString(b.OfText.Text)
			}
			if b.OfImage != nil && b.OfImage.Source.OfBase64 != nil {
				mime = string(b.OfImage.Source.OfBase64.MediaType)
				image, _ = base64.StdEncoding.DecodeString(b.OfImage.Source.OfBase64.Data)
			}
		}
	}
	var out string
	var err error
	f.mu.Lock()
	textFn, mediaFn := f.Text, f.Media
	if image != nil {
		f.MediaCalls = append(f.MediaCalls, clients.MediaRequest{MIME: mime, Data: image, Prompt: text.String()})
	} else {
		f.Prompts = append(f.Prompts, text.String())
	}
	f.mu.Unlock()
	switch {
	case image != nil && mediaFn != nil:
		out, err = mediaFn(clients.MediaRequest{MIME: mime, Data: image, Prompt: text.String()})
	case image == nil && textFn != nil:
		out, err = textFn(text.String())
	default:
		err = errors.New("fake: no handler")
	}
	if err != nil {
		return nil, err
	}
	return llmtest.Text(out), nil
}

// Transcribe implements stt.Transcriber.
func (f *FakeAI) Transcribe(_ context.Context, a stt.Audio) (*stt.Transcript, error) {
	req := clients.MediaRequest{MIME: a.MIME, Data: a.Data}
	f.mu.Lock()
	f.MediaCalls = append(f.MediaCalls, req)
	fn := f.Media
	f.mu.Unlock()
	if fn == nil {
		return nil, errors.New("fake: no media handler")
	}
	raw, err := fn(req)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Segments []struct {
			Start float64 `json:"start_seconds"`
			Text  string  `json:"text"`
		} `json:"segments"`
	}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		return nil, errors.New("fake: bad transcript json")
	}
	if len(doc.Segments) == 0 {
		return nil, stt.ErrNoSpeech
	}
	tr := &stt.Transcript{}
	for _, s := range doc.Segments {
		tr.Segments = append(tr.Segments, stt.Segment{Start: time.Duration(s.Start * float64(time.Second)), Text: s.Text})
		tr.Text += s.Text + "\n"
	}
	return tr, nil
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
