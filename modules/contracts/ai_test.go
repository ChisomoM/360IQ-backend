package contracts

import (
	"context"
	"errors"
	"testing"

	"backend/external/clients"
	"backend/internal/llm"
	"backend/internal/llm/llmtest"
)

func TestLLMAdapter(t *testing.T) {
	if NewLLM(llmtest.New().SetConfigured(false)) != nil {
		t.Fatal("an unconfigured client gives no AI, so terms are entered by hand")
	}

	fake := llmtest.New().PushResponses(llmtest.Text("terms"), llmtest.Text("page text"))
	ai := NewLLM(fake)
	ctx := withTenant(context.Background(), "tenant-a")

	got, err := ai.Complete(ctx, "read this")
	if err != nil || got != "terms" {
		t.Fatalf("complete = %q, %v", got, err)
	}
	got, err = ai.GenerateFromMedia(ctx, clients.MediaRequest{MIME: "application/pdf", Data: []byte("%PDF"), Prompt: "transcribe"})
	if err != nil || got != "page text" {
		t.Fatalf("media = %q, %v", got, err)
	}
	reqs := fake.Requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d", len(reqs))
	}
	for _, r := range reqs {
		if r.Meta.TenantID != "tenant-a" || !r.Meta.Sensitive || r.Role != llm.RoleExtract {
			t.Errorf("each call is attributed to the tenant and kept out of logs: %+v", r.Meta)
		}
	}
	if u := reqs[1].Messages[0].OfUser; u == nil || len(u.Content) == 0 || u.Content[0].OfDocument == nil {
		t.Error("a PDF is sent as a document block")
	}

	if _, err := ai.GenerateFromMedia(ctx, clients.MediaRequest{MIME: "text/plain"}); !errors.Is(err, clients.ErrMediaUnsupported) {
		t.Errorf("other media types are refused: %v", err)
	}

	fake.PushResponses(llmtest.Refusal())
	if _, err := ai.Complete(ctx, "x"); llm.KindOf(err) != llm.KindRefusal {
		t.Errorf("a refusal is an error, never text: %v", err)
	}
}
