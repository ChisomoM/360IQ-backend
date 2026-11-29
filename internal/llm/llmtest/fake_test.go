package llmtest

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"backend/internal/llm"
)

type memLedger struct {
	mu   sync.Mutex
	recs []llm.CallRecord
}

func (l *memLedger) Record(_ context.Context, rec llm.CallRecord) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.recs = append(l.recs, rec)
}

func TestScriptOrder(t *testing.T) {
	f := New().PushResponses(Text("one"), Text("two"))
	for _, want := range []string{"one", "two"} {
		resp, err := f.Turn(context.Background(), llm.TurnRequest{})
		if err != nil {
			t.Fatal(err)
		}
		if got := resp.Message.Content[0].AsText().Text; got != want {
			t.Fatalf("got %q want %q", got, want)
		}
	}
}

func TestEmptyScript(t *testing.T) {
	f := New()
	_, err := f.Turn(context.Background(), llm.TurnRequest{})
	if err == nil {
		t.Fatal("expected error")
	}
	if llm.KindOf(err) != llm.KindFatal {
		t.Fatalf("kind = %q", llm.KindOf(err))
	}
}

func TestScriptedError(t *testing.T) {
	f := New().PushError(llm.KindRetryable, errors.New("overloaded"))
	_, err := f.Turn(context.Background(), llm.TurnRequest{})
	if llm.KindOf(err) != llm.KindRetryable {
		t.Fatalf("kind = %q", llm.KindOf(err))
	}
}

func TestRecording(t *testing.T) {
	f := New().PushResponses(Text("a"))
	_, _ = f.Turn(context.Background(), llm.TurnRequest{Role: llm.RoleLoop, MaxTokens: 7})
	reqs := f.Requests()
	if len(reqs) != 1 || reqs[0].Role != llm.RoleLoop || reqs[0].MaxTokens != 7 {
		t.Fatalf("requests = %+v", reqs)
	}

	id1, _ := f.UploadFile(context.Background(), llm.FileUpload{Name: "a.pdf"})
	f.PushUpload("custom", nil)
	id2, _ := f.UploadFile(context.Background(), llm.FileUpload{Name: "b.pdf"})
	id3, _ := f.UploadFile(context.Background(), llm.FileUpload{Name: "c.pdf"})
	if id1 != "file_1" || id2 != "custom" || id3 != "file_3" {
		t.Fatalf("ids = %q %q %q", id1, id2, id3)
	}
	if ups := f.Uploads(); len(ups) != 3 || ups[1].Name != "b.pdf" {
		t.Fatalf("uploads = %+v", ups)
	}
}

func TestLedger(t *testing.T) {
	l := &memLedger{}
	f := &Fake{Ledger: l}
	f.PushResponses(Text("a"))
	_, _ = f.Turn(context.Background(), llm.TurnRequest{})
	_, _ = f.Turn(context.Background(), llm.TurnRequest{}) // script empty
	_, _ = f.UploadFile(context.Background(), llm.FileUpload{})
	if len(l.recs) != 3 {
		t.Fatalf("records = %d", len(l.recs))
	}
	if l.recs[0].Usage != DefaultUsage || l.recs[0].Model != DefaultModel {
		t.Fatalf("rec0 = %+v", l.recs[0])
	}
	if l.recs[1].ErrorKind != llm.KindFatal {
		t.Fatalf("rec1 kind = %q", l.recs[1].ErrorKind)
	}
}

func TestToolUseInputDecodes(t *testing.T) {
	type args struct {
		Query string `json:"query"`
		Limit int    `json:"limit"`
	}
	resp := ToolUse("toolu_1", "search", args{Query: "rates", Limit: 3})
	if resp.Message.StopReason != anthropic.BetaStopReasonToolUse {
		t.Fatalf("stop reason = %q", resp.Message.StopReason)
	}
	blk := resp.Message.Content[0]
	if blk.Type != "tool_use" || blk.ID != "toolu_1" || blk.Name != "search" {
		t.Fatalf("block = %+v", blk)
	}
	var got args
	if err := json.Unmarshal(blk.Input, &got); err != nil {
		t.Fatal(err)
	}
	if got != (args{Query: "rates", Limit: 3}) {
		t.Fatalf("input = %+v", got)
	}
}

func TestToolUsesParallel(t *testing.T) {
	resp := ToolUses(Call{ID: "a", Name: "x", Input: map[string]int{"n": 1}}, Call{ID: "b", Name: "y"})
	if len(resp.Message.Content) != 2 || resp.Message.Content[1].ID != "b" {
		t.Fatalf("content = %+v", resp.Message.Content)
	}
}

func TestRefusalAndJSON(t *testing.T) {
	if got := Refusal().Message.StopReason; got != anthropic.BetaStopReasonRefusal {
		t.Fatalf("stop reason = %q", got)
	}
	resp := JSON(map[string]string{"k": "v"})
	var out map[string]string
	if err := json.Unmarshal([]byte(resp.Message.Content[0].AsText().Text), &out); err != nil || out["k"] != "v" {
		t.Fatalf("json = %v err=%v", out, err)
	}
}

func TestUsageAndModel(t *testing.T) {
	resp := Text("x")
	if resp.Model != DefaultModel || resp.Usage.InputTokens == 0 || resp.Message.Usage.OutputTokens == 0 {
		t.Fatalf("defaults wrong: %+v", resp)
	}
	WithUsage(resp, llm.Usage{InputTokens: 5, OutputTokens: 6, CacheReadTokens: 2})
	WithModel(resp, "claude-haiku-5-5")
	if resp.Usage.InputTokens != 5 || resp.Message.Usage.CacheReadInputTokens != 2 || string(resp.Message.Model) != "claude-haiku-5-5" {
		t.Fatalf("overrides wrong: %+v", resp)
	}
}

func TestToParamRoundTrip(t *testing.T) {
	resp := ToolUse("toolu_1", "search", map[string]any{"query": "rates"})
	param := resp.Message.ToParam()
	if param.OfAssistant == nil || len(param.OfAssistant.Content) != 1 {
		t.Fatalf("param = %+v", param)
	}
	tu := param.OfAssistant.Content[0].OfToolUse
	if tu == nil || tu.ID != "toolu_1" || tu.Name != "search" {
		t.Fatalf("tool use param = %+v", tu)
	}

	// The param must marshal, and an assistant text turn must round trip too.
	msgs := []anthropic.BetaMessageParam{
		anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock("hi")),
		param,
		Text("done").Message.ToParam(),
	}
	b, err := json.Marshal(msgs)
	if err != nil {
		t.Fatal(err)
	}
	var generic []map[string]any
	if err := json.Unmarshal(b, &generic); err != nil || len(generic) != 3 {
		t.Fatalf("marshalled = %s err=%v", b, err)
	}
	if generic[1]["role"] != "assistant" {
		t.Fatalf("role = %v", generic[1]["role"])
	}
}
