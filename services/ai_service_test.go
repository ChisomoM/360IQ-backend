package services

import (
	"context"
	"errors"
	"strings"
	"testing"

	"backend/internal/llm"
	"backend/internal/llm/llmtest"

	"github.com/google/uuid"
)

func testActor() AIActor {
	id := uuid.New()
	return AIActor{TenantID: "tenant-1", UserID: &id}
}

func TestSummarizeParsesStructuredResult(t *testing.T) {
	fake := llmtest.New().Push(llmtest.JSON(map[string]any{
		"summary":    "A short summary.",
		"key_points": []string{"one", "two"},
		"doc_type":   "memo",
		"language":   "English",
	}), nil)
	svc := NewAIService(fake, nil)
	actor := testActor()

	got, err := svc.Summarize(context.Background(), actor, "some document text", "Title", "memo")
	if err != nil {
		t.Fatal(err)
	}
	if got.Summary != "A short summary." || len(got.KeyPoints) != 2 || got.DocType != "memo" || got.Language != "English" {
		t.Fatalf("unexpected summary: %+v", got)
	}

	reqs := fake.Requests()
	if len(reqs) != 1 {
		t.Fatalf("want 1 request, got %d", len(reqs))
	}
	r := reqs[0]
	if r.Meta.Feature != "documents.summarize" || r.Meta.TenantID != "tenant-1" || r.Meta.UserID == nil || *r.Meta.UserID != *actor.UserID {
		t.Fatalf("bad meta: %+v", r.Meta)
	}
	if !r.Meta.Sensitive {
		t.Fatal("document calls must be marked sensitive")
	}
	if r.Role != llm.RoleExtract || r.Model != "" {
		t.Fatalf("role=%q model=%q", r.Role, r.Model)
	}
	if r.OutputSchema == nil {
		t.Fatal("structured output schema not set")
	}
	if r.MaxTokens == 0 {
		t.Fatal("max tokens not set")
	}
}

func TestAnalyzeParsesStructuredResult(t *testing.T) {
	fake := llmtest.New().Push(llmtest.JSON(map[string]any{
		"insights":     "Revenue is up.",
		"themes":       []string{"revenue"},
		"entities":     []string{"Acme"},
		"sentiment":    "positive",
		"action_items": []string{},
	}), nil)
	svc := NewAIService(fake, nil)

	got, err := svc.Analyze(context.Background(), testActor(), "text", "Title", "report")
	if err != nil {
		t.Fatal(err)
	}
	if got.Insights != "Revenue is up." || got.Sentiment != "positive" || got.Entities[0] != "Acme" || got.ActionItems == nil {
		t.Fatalf("unexpected analysis: %+v", got)
	}
	if f := fake.Requests()[0].Meta.Feature; f != "documents.analyze" {
		t.Fatalf("feature %q", f)
	}
}

func TestPredictiveParsesStructuredResult(t *testing.T) {
	fake := llmtest.New().Push(llmtest.JSON(map[string]any{
		"summary":             "Trend is flat.",
		"key_predictions":     []string{"p1"},
		"anomalies_and_risks": []string{"a1"},
		"recommendations":     []string{"r1"},
		"confidence_indicators": map[string]any{
			"data_quality": "high", "predictability": "medium", "sample_size": "limited",
		},
	}), nil)
	svc := NewAIService(fake, nil)

	got, err := svc.GeneratePredictiveAnalysis(context.Background(), testActor(), "{}", "doc", "metrics")
	if err != nil {
		t.Fatal(err)
	}
	if got.Summary != "Trend is flat." || got.ConfidenceIndicators["data_quality"] != "high" {
		t.Fatalf("unexpected result: %+v", got)
	}
	r := fake.Requests()[0]
	if r.Meta.Feature != "documents.predict" || r.Role != llm.RoleExtract || r.OutputSchema == nil {
		t.Fatalf("bad request: %+v", r)
	}
}

func TestStructuredBadOutput(t *testing.T) {
	svc := NewAIService(llmtest.New().Push(llmtest.Text("not json at all"), nil), nil)
	_, err := svc.Summarize(context.Background(), testActor(), "text", "T", "memo")
	if !errors.Is(err, ErrAIBadOutput) {
		t.Fatalf("want ErrAIBadOutput, got %v", err)
	}
}

func TestChatSendsRealHistory(t *testing.T) {
	fake := llmtest.New().Push(llmtest.Text("  the reply  "), nil)
	svc := NewAIService(fake, nil)

	history := []map[string]string{
		{"role": "assistant", "content": "stray greeting"}, // leading assistant is dropped
		{"role": "user", "content": "first question"},
		{"role": "assistant", "content": "first answer"},
		{"role": "system", "content": "ignored"},
		{"role": "user", "content": ""},
		{"role": "user", "content": "second question"},
	}
	reply, err := svc.Chat(context.Background(), testActor(), "third question", history)
	if err != nil {
		t.Fatal(err)
	}
	if reply != "the reply" {
		t.Fatalf("reply %q", reply)
	}

	r := fake.Requests()[0]
	if r.Meta.Feature != "chat.reply" || r.Role != llm.RoleLoop || r.OutputSchema != nil {
		t.Fatalf("bad request: %+v", r.Meta)
	}
	type want struct{ role, text string }
	wants := []want{
		{"user", "first question"},
		{"assistant", "first answer"},
		{"user", "second question\n\nthird question"},
	}
	if len(r.Messages) != len(wants) {
		t.Fatalf("want %d messages, got %d", len(wants), len(r.Messages))
	}
	for i, w := range wants {
		m := r.Messages[i]
		var role, text string
		switch {
		case m.OfUser != nil:
			role, text = "user", m.OfUser.Content[0].OfText.Text
		case m.OfAssistant != nil:
			role, text = "assistant", m.OfAssistant.Content[0].OfText.Text
		}
		if role != w.role || text != w.text {
			t.Fatalf("message %d: got %s %q, want %s %q", i, role, text, w.role, w.text)
		}
	}
}

func TestChatWithDocumentPutsDocumentInSystem(t *testing.T) {
	fake := llmtest.New().Push(llmtest.Text("answer"), nil)
	svc := NewAIService(fake, nil)

	_, err := svc.ChatWithDocument(context.Background(), testActor(), "what is it?", "Doc", "memo", "BODY TEXT", nil)
	if err != nil {
		t.Fatal(err)
	}
	r := fake.Requests()[0]
	if len(r.System) != 2 || !strings.Contains(r.System[1].Text, "BODY TEXT") {
		t.Fatalf("document not in system blocks: %+v", r.System)
	}
	if !r.CacheSystem {
		t.Fatal("document chat should cache the system prompt")
	}
	if len(r.Messages) != 1 || r.Messages[0].OfUser == nil {
		t.Fatalf("want one user message, got %d", len(r.Messages))
	}
}

func TestTruncateText(t *testing.T) {
	short := strings.Repeat("a", 100)
	if truncateText(short) != short {
		t.Fatal("short text changed")
	}
	long := strings.Repeat("é", maxInputRunes+50)
	got := truncateText(long)
	if !strings.HasSuffix(got, "[... text truncated for length ...]") {
		t.Fatal("missing truncation marker")
	}
	if strings.Count(got, "é") != maxInputRunes {
		t.Fatalf("kept %d runes", strings.Count(got, "é"))
	}
}

func TestErrorKindsPassThrough(t *testing.T) {
	for _, kind := range []llm.ErrorKind{llm.KindNotConfigured, llm.KindRefusal, llm.KindRetryable, llm.KindFatal} {
		fake := llmtest.New().PushError(kind, errors.New("provider detail")).PushError(kind, errors.New("provider detail"))
		svc := NewAIService(fake, nil)
		_, err := svc.Summarize(context.Background(), testActor(), "text", "T", "memo")
		if llm.KindOf(err) != kind {
			t.Fatalf("summarize kind %q: got %q (%v)", kind, llm.KindOf(err), err)
		}
		_, err = svc.Chat(context.Background(), testActor(), "hi", nil)
		if llm.KindOf(err) != kind {
			t.Fatalf("chat kind %q: got %q (%v)", kind, llm.KindOf(err), err)
		}
	}
}

func TestNewAIActor(t *testing.T) {
	id := uuid.New()
	if a := NewAIActor("t", id.String()); a.UserID == nil || *a.UserID != id || a.TenantID != "t" {
		t.Fatalf("bad actor %+v", a)
	}
	if a := NewAIActor("t", "not-a-uuid"); a.UserID != nil {
		t.Fatal("bad id should give nil user")
	}
}
