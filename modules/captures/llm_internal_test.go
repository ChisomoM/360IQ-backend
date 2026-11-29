package captures

import (
	"context"
	"errors"
	"strings"
	"testing"

	"backend/internal/llm"
	"backend/internal/llm/llmtest"
	"backend/internal/stt"
	"backend/models"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/google/uuid"
)

const noteAnswer = `{"fields":[
 {"key":"person_first_name","value":"Chipo","confidence":0.9},
 {"key":"company_name","value":"Zamsolar","confidence":0.9},
 {"key":"need","value":"quote for 10 panels","confidence":0.4}]}`

const cardAnswer = `{"fields":[
 {"key":"person_first_name","value":"Bwalya","confidence":0.97,"region":"top line"},
 {"key":"company_name","value":"Mukuba Copper Ltd","confidence":0.98,"region":"logo"}]}`

func testCapture(method string) *models.Capture {
	c := &models.Capture{CreatedBy: uuid.New(), Method: method, MediaKey: "captures/t1/card.jpg", MediaMIME: "image/jpeg"}
	c.TenantID = "t1"
	return c
}

func TestExtractFieldsNoteUsesStructuredSensitiveExtractCall(t *testing.T) {
	fake := llmtest.New().Push(llmtest.Text(noteAnswer), nil)
	s := NewService(fake, nil, nil)
	c := testCapture(MethodNote)
	ext, err := s.extractFields(context.Background(), c, "captures.extract_note", MethodNote, 0,
		anthropic.NewBetaTextBlock(textPrompt(MethodNote, "Met Chipo of Zamsolar")))
	if err != nil {
		t.Fatal(err)
	}
	if len(ext.Fields) != 3 || ext.Fields[0].Origin != "note" {
		t.Errorf("fields: %+v", ext.Fields)
	}
	reqs := fake.Requests()
	if len(reqs) != 1 {
		t.Fatalf("calls: %d", len(reqs))
	}
	r := reqs[0]
	if r.Role != llm.RoleExtract || r.Meta.Feature != "captures.extract_note" || !r.Meta.Sensitive {
		t.Errorf("role=%s meta=%+v", r.Role, r.Meta)
	}
	if r.Meta.TenantID != "t1" || r.Meta.UserID == nil || *r.Meta.UserID != c.CreatedBy {
		t.Errorf("attribution: %+v", r.Meta)
	}
	if r.OutputSchema == nil || len(r.Tools) != 0 || r.Server != nil {
		t.Error("structured output only: a schema, no tools")
	}
	if !strings.Contains(r.Messages[0].OfUser.Content[0].OfText.Text, "Met Chipo of Zamsolar") {
		t.Error("the note must reach the model")
	}
}

func TestReadCardSendsImageBlock(t *testing.T) {
	fake := llmtest.New().Push(llmtest.Text(cardAnswer), nil)
	store := NewMemoryStore()
	img := append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, []byte("card")...)
	c := testCapture(MethodCard)
	store.Put(context.Background(), c.MediaKey, "image/jpeg", img)
	s := NewService(fake, nil, store)

	ext, err := s.readCard(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	if len(ext.Fields) != 2 || ext.Fields[0].Origin != "card, top line" {
		t.Errorf("fields: %+v", ext.Fields)
	}
	r := fake.Requests()[0]
	if r.Meta.Feature != "captures.extract_card" || !r.Meta.Sensitive || r.Role != llm.RoleExtract {
		t.Errorf("meta: %+v role=%s", r.Meta, r.Role)
	}
	var sawImage, sawText bool
	for _, b := range r.Messages[0].OfUser.Content {
		if b.OfImage != nil && b.OfImage.Source.OfBase64 != nil {
			sawImage = string(b.OfImage.Source.OfBase64.MediaType) == "image/jpeg" && b.OfImage.Source.OfBase64.Data != ""
		}
		if b.OfText != nil && strings.Contains(b.OfText.Text, "business cards") {
			sawText = true
		}
	}
	if !sawImage || !sawText {
		t.Errorf("the card is an image block with the card prompt: image=%v text=%v", sawImage, sawText)
	}
	gone := testCapture(MethodCard)
	gone.MediaKey = "captures/t1/gone.jpg"
	if _, err := s.readCard(context.Background(), gone); !errors.Is(err, ErrBlobMissing) {
		t.Errorf("a missing file: %v", err)
	}
}

func TestExtractFieldsRefusalAndErrorPaths(t *testing.T) {
	ctx := context.Background()
	c := testCapture(MethodNote)
	content := anthropic.NewBetaTextBlock("x")

	// the real client returns a KindRefusal error; the fake can also return the refusal reply itself
	fake := llmtest.New().Push(llmtest.Refusal(), nil).PushError(llm.KindRefusal, errors.New("refusal"))
	s := NewService(fake, nil, nil)
	for i := 0; i < 2; i++ {
		_, err := s.extractFields(ctx, c, "captures.extract_note", MethodNote, 0, content)
		if llm.KindOf(err) != llm.KindRefusal || classify(err) != "refused" {
			t.Errorf("refusal %d: kind=%s code=%s", i, llm.KindOf(err), classify(err))
		}
	}

	fake = llmtest.New().PushError(llm.KindRetryable, errors.New("overloaded: Bwalya secret")).Push(llmtest.Text("sorry, no"), nil)
	s = NewService(fake, nil, nil)
	if _, err := s.extractFields(ctx, c, "captures.extract_note", MethodNote, 0, content); classify(err) != "provider_error" {
		t.Errorf("provider error: %s", classify(err))
	}
	if _, err := s.extractFields(ctx, c, "captures.extract_note", MethodNote, 0, content); !errors.Is(err, ErrInvalidOutput) {
		t.Errorf("a reply that is not JSON fields: %v", err)
	}

	s = NewService(llmtest.New().SetConfigured(false), nil, nil)
	if _, err := s.extractFields(ctx, c, "captures.extract_note", MethodNote, 0, content); classify(err) != "not_configured" {
		t.Errorf("unconfigured: %s", classify(err))
	}
}

type fakeSTT struct {
	avail bool
	tr    *stt.Transcript
	err   error
	calls []stt.Audio
}

func (f *fakeSTT) Available() bool { return f.avail }
func (f *fakeSTT) Transcribe(_ context.Context, a stt.Audio) (*stt.Transcript, error) {
	f.calls = append(f.calls, a)
	return f.tr, f.err
}

func TestVoiceAvailableFollowsTranscriber(t *testing.T) {
	store := NewMemoryStore()
	ok := llmtest.New()
	cases := []struct {
		name string
		s    *Service
		want bool
	}{
		{"all present", NewService(ok, &fakeSTT{avail: true}, store), true},
		{"nil transcriber", NewService(ok, nil, store), false},
		{"transcriber says unavailable", NewService(ok, &fakeSTT{avail: false}, store), false},
		{"no model", NewService(nil, &fakeSTT{avail: true}, store), false},
		{"model not configured", NewService(llmtest.New().SetConfigured(false), &fakeSTT{avail: true}, store), false},
		{"no store", NewService(ok, &fakeSTT{avail: true}, nil), false},
	}
	for _, c := range cases {
		if got := c.s.VoiceAvailable(); got != c.want {
			t.Errorf("%s: VoiceAvailable = %v, want %v", c.name, got, c.want)
		}
	}
}
