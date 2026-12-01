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

// AI is what ContractIQ needs from the model: plain text completion and reading a
// scanned PDF or an image. Production passes LLM, which runs both on the shared
// internal/llm client CaptureIQ uses, so there is no second AI integration.
type AI interface {
	Complete(ctx context.Context, prompt string) (string, error)
	GenerateFromMedia(ctx context.Context, req clients.MediaRequest) (string, error)
}

// Token limits for one call. A transcribed scan can be long; a terms answer is short.
const (
	completeMaxTokens = 8000
	mediaMaxTokens    = 32000
)

// LLM adapts an llm.Client to AI. Every call is marked Sensitive (contracts name
// people and money) and is attributed to the tenant set with withTenant.
type LLM struct{ Client llm.Client }

// NewLLM returns nil when the client has no key, so the service sees no AI and
// contracts fall back to terms entered by hand.
func NewLLM(c llm.Client) AI {
	if c == nil || !c.Configured() {
		return nil
	}
	return LLM{Client: c}
}

type tenantKey struct{}

// withTenant attributes the model calls made with ctx to tenantID in the cost ledger.
func withTenant(ctx context.Context, tenantID string) context.Context {
	return context.WithValue(ctx, tenantKey{}, tenantID)
}

func meta(ctx context.Context, feature string) llm.CallMeta {
	t, _ := ctx.Value(tenantKey{}).(string)
	return llm.ScopeMeta(ctx, llm.CallMeta{TenantID: t, Feature: feature, Sensitive: true})
}

// Complete sends prompt as one user message and returns the reply text.
func (a LLM) Complete(ctx context.Context, prompt string) (string, error) {
	return a.turn(ctx, "contracts.extract", completeMaxTokens, anthropic.NewBetaTextBlock(prompt))
}

// GenerateFromMedia sends a PDF or an image with the instruction in req.Prompt.
func (a LLM) GenerateFromMedia(ctx context.Context, req clients.MediaRequest) (string, error) {
	data := base64.StdEncoding.EncodeToString(req.Data)
	var media anthropic.BetaContentBlockParamUnion
	switch {
	case req.MIME == "application/pdf":
		media = anthropic.NewBetaDocumentBlock(anthropic.BetaBase64PDFSourceParam{Data: data})
	case strings.HasPrefix(req.MIME, "image/"):
		media = anthropic.NewBetaImageBlock(anthropic.BetaBase64ImageSourceParam{
			Data: data, MediaType: anthropic.BetaBase64ImageSourceMediaType(req.MIME),
		})
	default:
		return "", clients.ErrMediaUnsupported
	}
	return a.turn(ctx, "contracts.read_scan", mediaMaxTokens, media, anthropic.NewBetaTextBlock(req.Prompt))
}

func (a LLM) turn(ctx context.Context, feature string, maxTokens int64, content ...anthropic.BetaContentBlockParamUnion) (string, error) {
	resp, err := a.Client.Turn(ctx, llm.TurnRequest{
		Meta:      meta(ctx, feature),
		Role:      llm.RoleExtract,
		Messages:  []anthropic.BetaMessageParam{anthropic.NewBetaUserMessage(content...)},
		MaxTokens: maxTokens,
	})
	if err != nil {
		return "", err
	}
	if resp == nil || resp.Message == nil {
		return "", errors.New("empty model reply")
	}
	switch resp.Message.StopReason {
	case anthropic.BetaStopReasonRefusal:
		return "", &llm.Error{Kind: llm.KindRefusal, Err: errors.New("the model declined this content")}
	case anthropic.BetaStopReasonMaxTokens:
		return "", errors.New("model reply cut off at the token limit")
	}
	var b strings.Builder
	for _, blk := range resp.Message.Content {
		if blk.Type == "text" {
			b.WriteString(blk.Text)
		}
	}
	return b.String(), nil
}
