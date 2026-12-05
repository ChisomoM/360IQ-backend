package contracts

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"

	"backend/external/clients"
	"backend/internal/llm"

	"github.com/anthropics/anthropic-sdk-go/v2"
)

// maxAnswerTokens bounds one answer: the terms of one part of a contract, or the
// transcript of a scanned one.
const maxAnswerTokens = 16000

type tenantKey struct{}

// withTenant records whose contract is being read, for the AI cost ledger.
func withTenant(ctx context.Context, tenantID string) context.Context {
	return context.WithValue(ctx, tenantKey{}, tenantID)
}

type llmAI struct{ client llm.Client }

// NewLLM adapts the shared Claude client to what ContractIQ needs. It returns nil
// when no model is configured, so terms are entered by hand.
func NewLLM(client llm.Client) AI {
	if client == nil || !client.Configured() {
		return nil
	}
	return llmAI{client: client}
}

// Complete answers a text prompt.
func (a llmAI) Complete(ctx context.Context, prompt string) (string, error) {
	return a.ask(ctx, anthropic.NewBetaTextBlock(prompt))
}

// GenerateFromMedia reads a PDF or an image.
func (a llmAI) GenerateFromMedia(ctx context.Context, req clients.MediaRequest) (string, error) {
	data := base64.StdEncoding.EncodeToString(req.Data)
	var file anthropic.BetaContentBlockParamUnion
	switch req.MIME {
	case "application/pdf":
		file = anthropic.NewBetaDocumentBlock(anthropic.BetaBase64PDFSourceParam{Data: data})
	case "image/jpeg", "image/png", "image/webp":
		file = anthropic.NewBetaImageBlock(anthropic.BetaBase64ImageSourceParam{
			Data: data, MediaType: anthropic.BetaBase64ImageSourceMediaType(req.MIME),
		})
	default:
		return "", clients.ErrMediaUnsupported
	}
	return a.ask(ctx, file, anthropic.NewBetaTextBlock(req.Prompt))
}

// ask runs one turn. A refusal or a cut-off answer is an error, never text. The
// call is Sensitive: contract content is not logged.
func (a llmAI) ask(ctx context.Context, content ...anthropic.BetaContentBlockParamUnion) (string, error) {
	tenant, _ := ctx.Value(tenantKey{}).(string)
	resp, err := a.client.Turn(ctx, llm.TurnRequest{
		Meta:      llm.CallMeta{TenantID: tenant, Feature: "contracts.read", Sensitive: true},
		Role:      llm.RoleExtract,
		Messages:  []anthropic.BetaMessageParam{anthropic.NewBetaUserMessage(content...)},
		MaxTokens: maxAnswerTokens,
	})
	if err != nil {
		return "", err
	}
	if resp == nil || resp.Message == nil {
		return "", ErrInvalidOutput
	}
	switch resp.Message.StopReason {
	case anthropic.BetaStopReasonRefusal:
		return "", &llm.Error{Kind: llm.KindRefusal, Err: errors.New("the model declined this content")}
	case anthropic.BetaStopReasonMaxTokens:
		return "", ErrInvalidOutput
	}
	var b strings.Builder
	for _, blk := range resp.Message.Content {
		if blk.Type == "text" {
			b.WriteString(blk.Text)
		}
	}
	if strings.TrimSpace(b.String()) == "" {
		return "", ErrInvalidOutput
	}
	return b.String(), nil
}
