package clients

import (
	"bytes"
	"context"
	"errors"
	"log"
	"net/url"
	"strings"
	"testing"
)

func TestNewCaptureAIUsesOnlyConfiguredKeysAndNeverBuiltInOnes(t *testing.T) {
	if NewCaptureAI(AIConfig{}) != nil {
		t.Fatal("no keys means not configured, not a built-in key")
	}
	ai := NewCaptureAI(AIConfig{GeminiKey: "g", ClaudeKey: "c", GeminiModel: "m1", ClaudeModel: "m2"})
	if ai == nil || len(ai.text) != 2 {
		t.Fatalf("%+v", ai)
	}
	if _, ok := ai.text[0].(*ClaudeClient); !ok {
		t.Error("claude goes first by default")
	}
	chosen := NewCaptureAI(AIConfig{Provider: "gemini", GeminiKey: "g", ClaudeKey: "c", GeminiModel: "m1", ClaudeModel: "m2"})
	if _, ok := chosen.text[0].(*GeminiClient); !ok {
		t.Error("the configured provider goes first")
	}
	only := NewCaptureAI(AIConfig{GeminiKey: "g", GeminiModel: "m"})
	if len(only.text) != 1 || len(only.media) != 1 {
		t.Error("a provider without a key is not used")
	}
}

type fakeMedia struct {
	err   error
	out   string
	calls int
}

func (f *fakeMedia) GenerateFromMedia(context.Context, MediaRequest) (string, error) {
	f.calls++
	return f.out, f.err
}

func TestMediaFallbackSkipsProvidersThatCannotReadTheType(t *testing.T) {
	claude := &fakeMedia{err: ErrMediaUnsupported}
	gemini := &fakeMedia{out: "ok"}
	ai := &CaptureAI{media: []MediaGenerator{claude, gemini}}
	out, err := ai.GenerateFromMedia(context.Background(), MediaRequest{MIME: "audio/webm"})
	if err != nil || out != "ok" || claude.calls != 1 || gemini.calls != 1 {
		t.Fatalf("%v %q", err, out)
	}
	boom := errors.New("boom")
	ai = &CaptureAI{media: []MediaGenerator{&fakeMedia{err: ErrMediaUnsupported}, &fakeMedia{err: boom}}}
	if _, err := ai.GenerateFromMedia(context.Background(), MediaRequest{}); !errors.Is(err, boom) {
		t.Errorf("a real failure is reported, got %v", err)
	}
	ai = &CaptureAI{media: []MediaGenerator{&fakeMedia{err: ErrMediaUnsupported}}}
	if _, err := ai.GenerateFromMedia(context.Background(), MediaRequest{}); !errors.Is(err, ErrMediaUnsupported) {
		t.Errorf("%v", err)
	}
}

func TestClaudeRefusesAudioWithoutCallingTheAPI(t *testing.T) {
	c := &ClaudeClient{apiKey: "k", model: "m"}
	if _, err := c.GenerateFromMedia(context.Background(), MediaRequest{MIME: "audio/webm", Data: []byte{1}}); !errors.Is(err, ErrMediaUnsupported) {
		t.Errorf("%v", err)
	}
}

func TestSensitiveCallsNeverLogResponseBodies(t *testing.T) {
	var buf bytes.Buffer
	aiLogOnce.Do(func() {})
	old := aiLogger
	aiLogger = log.New(&buf, "", 0)
	defer func() { aiLogger = old }()

	logAIFailure(WithSensitive(context.Background()), "gemini", "m", `{"candidates":[{"text":"Bwalya Mwansa bwalya@x.com"}]}`)
	if strings.Contains(buf.String(), "Bwalya") || strings.Contains(buf.String(), "bwalya@") || !strings.Contains(buf.String(), "withheld") {
		t.Errorf("sensitive log line leaked: %q", buf.String())
	}
	buf.Reset()
	logAIFailure(context.Background(), "gemini", "m", "plain error body")
	if !strings.Contains(buf.String(), "plain error body") {
		t.Error("non-sensitive calls keep their existing logging")
	}
}

func TestTransportErrorsDoNotCarryTheAPIKeyInTheURL(t *testing.T) {
	err := &url.Error{Op: "Post", URL: "https://generativelanguage.googleapis.com/v1beta/models/m:generateContent?key=SECRETKEY", Err: errors.New("connection refused")}
	if got := sanitizeHTTPError(err); strings.Contains(got, "SECRETKEY") || !strings.Contains(got, "connection refused") {
		t.Errorf("%q", got)
	}
}
