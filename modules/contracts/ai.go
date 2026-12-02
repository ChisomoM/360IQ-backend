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

// aiFeature is the cost ledger feature of every ContractIQ model call.
const aiFeature = "contracts.read"

// aiMaxTokens leaves room for the page by page text of a scanned contract.
const aiMaxTokens = 16000

type tenantKey struct{}

// withTenant tags ctx so a model call is recorded against the right tenant.
func withTenant(ctx context.Context, tenantID string) context.Context {
	return context.WithValue(ctx, tenantKey{}, tenantID)
}

// claudeAI is AI on the Claude port.
type claudeAI struct{ llm llm.Client }

// NewClaudeAI returns the contract reader on Claude, or nil when no key is set,
// in which case terms are entered by hand.
func NewClaudeAI(client llm.Client) AI {
	if client == nil || !client.Configured() {
		return nil
	}
	return claudeAI{llm: client}
}

// Complete implements clients.TextCompleter.
func (a claudeAI) Complete(ctx context.Context, prompt string) (string, error) {
	return a.ask(ctx, anthropic.NewBetaTextBlock(prompt))
}

// GenerateFromMedia implements clients.MediaGenerator for PDFs and images.
func (a claudeAI) GenerateFromMedia(ctx context.Context, req clients.MediaRequest) (string, error) {
	data := base64.StdEncoding.EncodeToString(req.Data)
	var file anthropic.BetaContentBlockParamUnion
	switch mime := strings.ToLower(req.MIME); mime {
	case "application/pdf":
		file = anthropic.NewBetaDocumentBlock(anthropic.BetaBase64PDFSourceParam{Data: data})
	case "image/jpeg", "image/png", "image/webp", "image/gif":
		file = anthropic.NewBetaImageBlock(anthropic.BetaBase64ImageSourceParam{
			Data: data, MediaType: anthropic.BetaBase64ImageSourceMediaType(mime),
		})
	default:
		return "", clients.ErrMediaUnsupported
	}
	return a.ask(ctx, file, anthropic.NewBetaTextBlock(req.Prompt))
}

// ask sends one user message and returns the text of the answer. The call is
// marked sensitive, so nothing in it is logged.
func (a claudeAI) ask(ctx context.Context, content ...anthropic.BetaContentBlockParamUnion) (string, error) {
	tenantID, _ := ctx.Value(tenantKey{}).(string)
	resp, err := a.llm.Turn(ctx, llm.TurnRequest{
		Meta:      llm.CallMeta{TenantID: tenantID, Feature: aiFeature, Sensitive: true},
		Role:      llm.RoleExtract,
		Messages:  []anthropic.BetaMessageParam{anthropic.NewBetaUserMessage(content...)},
		MaxTokens: aiMaxTokens,
		Effort:    "low",
	})
	if err != nil {
		return "", err
	}
	if resp == nil || resp.Message == nil {
		return "", errors.New("contracts: the model sent no answer")
	}
	if resp.Message.StopReason == "max_tokens" {
		return "", errors.New("contracts: the model answer was cut off")
	}
	var b strings.Builder
	for _, block := range resp.Message.Content {
		if block.Type == "text" {
			b.WriteString(block.Text)
		}
	}
	if b.Len() == 0 {
		return "", errors.New("contracts: the model answer had no text")
	}
	return b.String(), nil
}
