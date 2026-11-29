package captures_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"backend/internal/llm"
	"backend/internal/llm/llmtest"
	"backend/internal/stt"
	"backend/modules/captures"
)

type stubSTT struct {
	tr    *stt.Transcript
	err   error
	calls []stt.Audio
}

func (s *stubSTT) Available() bool { return true }
func (s *stubSTT) Transcribe(_ context.Context, a stt.Audio) (*stt.Transcript, error) {
	s.calls = append(s.calls, a)
	return s.tr, s.err
}

func spoken() *stt.Transcript {
	return &stt.Transcript{Segments: []stt.Segment{
		{Start: 0, Text: "Just met Bwalya Mwansa from Mukuba Copper."},
		{Start: 12 * time.Second, Text: "They need 40 solar pumps, budget around 200 thousand kwacha."},
	}}
}

// withClients swaps the service's model and transcriber for scripted ones.
func (e *env) withClients(c llm.Client, tr stt.Transcriber) {
	now := e.now
	e.svc = captures.NewService(c, tr, e.store)
	e.svc.Now = func() time.Time { return now }
}

func TestVoiceTranscribesThenExtractsFromTranscript(t *testing.T) {
	e := newEnv(t)
	fake := llmtest.New().Push(llmtest.Text(voiceFieldsJSON), nil)
	tr := &stubSTT{tr: spoken()}
	e.withClients(fake, tr)

	c := e.voice(e.sales)
	if c.Status != captures.StatusNeedsReview || c.AIStatus != captures.AIOK {
		t.Fatalf("status=%s ai=%s err=%s", c.Status, c.AIStatus, c.AIError)
	}
	if len(tr.calls) != 1 || tr.calls[0].MIME != "audio/webm" || len(tr.calls[0].Data) == 0 {
		t.Fatalf("one transcription of the webm recording expected: %+v", tr.calls)
	}
	got := e.reload(c)
	if !strings.Contains(got.RawText, "[0:12] They need 40 solar pumps") || e.store.Count() != 0 || got.MediaDeletedAt == nil {
		t.Errorf("transcript kept, audio removed: %q files=%d", got.RawText, e.store.Count())
	}
	reqs := fake.Requests()
	if len(reqs) != 1 {
		t.Fatalf("one model call expected, got %d", len(reqs))
	}
	r := reqs[0]
	if r.Meta.Feature != "captures.extract_voice" || !r.Meta.Sensitive || r.Role != llm.RoleExtract || r.OutputSchema == nil {
		t.Errorf("request: %+v role=%s", r.Meta, r.Role)
	}
	if !strings.Contains(r.Messages[0].OfUser.Content[0].OfText.Text, "[0:12] They need 40 solar pumps") {
		t.Error("the transcript must be what the model reads")
	}
	v := e.svc.View(e.db, e.sales, c, nil, nil)
	if len(v.Fields) == 0 || v.Fields[0].Origin != "said at 0:00" {
		t.Errorf("fields: %+v", v.Fields)
	}
}

func TestVoiceTranscriberFailuresKeepTheRecording(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		code       string
		aiStatus   string
		wantStatus string
	}{
		{"unavailable", stt.ErrUnavailable, "transcription_unavailable", captures.AIUnavailable, captures.StatusAIFailed},
		{"no speech", stt.ErrNoSpeech, "no_speech", captures.AIFailed, captures.StatusAIFailed},
		{"too large", stt.ErrTooLarge, "too_large", captures.AIFailed, captures.StatusAIFailed},
		{"other error", errors.New("whisper said Bwalya"), "provider_error", captures.AIFailed, captures.StatusAIFailed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			fake := llmtest.New()
			e.withClients(fake, &stubSTT{err: tc.err})
			c := e.voice(e.sales)
			if c.Status != tc.wantStatus || c.AIError != tc.code || c.AIStatus != tc.aiStatus {
				t.Errorf("status=%s ai=%s err=%s", c.Status, c.AIStatus, c.AIError)
			}
			if e.store.Count() != 1 || e.reload(c).MediaDeletedAt != nil {
				t.Error("the recording is kept so a person can transcribe it")
			}
			if len(fake.Requests()) != 0 {
				t.Error("the model is not called without a transcript")
			}
		})
	}
}

func TestVoiceWithoutTranscriberIsUnavailableNotLost(t *testing.T) {
	e := newEnv(t)
	e.withClients(llmtest.New(), nil)
	c := e.voice(e.sales)
	if c.Status != captures.StatusAIFailed || c.AIError != "transcription_unavailable" || c.AIStatus != captures.AIUnavailable || e.store.Count() != 1 {
		t.Errorf("status=%s ai=%s err=%s files=%d", c.Status, c.AIStatus, c.AIError, e.store.Count())
	}
	if e.svc.VoiceAvailable() {
		t.Error("no transcriber means no voice capture")
	}
}

func TestNoteAndCardUseTheModelAndSurviveRefusal(t *testing.T) {
	e := newEnv(t)
	fake := llmtest.New().
		Push(llmtest.Text(`{"fields":[{"key":"person_first_name","value":"Chipo","confidence":0.9}]}`), nil).
		Push(llmtest.Text(cardJSON), nil).
		Push(llmtest.Refusal(), nil)
	e.withClients(fake, nil)

	n := e.note(e.sales, "Met Chipo at the stand")
	if n.Status != captures.StatusNeedsReview {
		t.Fatalf("note: %s %s", n.Status, n.AIError)
	}
	card := e.card(e.sales)
	if card.Status != captures.StatusNeedsReview {
		t.Fatalf("card: %s %s", card.Status, card.AIError)
	}
	refused := e.note(e.sales, "Another note")
	if refused.Status != captures.StatusAIFailed || refused.AIError != "refused" || refused.AIStatus != captures.AIFailed {
		t.Errorf("refusal: status=%s ai=%s err=%s", refused.Status, refused.AIStatus, refused.AIError)
	}
	if e.reload(refused).RawText != "Another note" {
		t.Error("the note text is kept after a refusal")
	}
	feats := []string{}
	for _, r := range fake.Requests() {
		feats = append(feats, r.Meta.Feature)
	}
	if strings.Join(feats, ",") != "captures.extract_note,captures.extract_card,captures.extract_note" {
		t.Errorf("features: %v", feats)
	}
}
