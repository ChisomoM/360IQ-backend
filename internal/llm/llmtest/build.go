package llmtest

import (
	"encoding/json"
	"fmt"

	"github.com/anthropics/anthropic-sdk-go/v2"

	"backend/internal/llm"
)

// DefaultModel is the model id set on every built response.
const DefaultModel = "claude-sonnet-5-5"

// DefaultUsage is the small non-zero usage given to every built response.
var DefaultUsage = llm.Usage{InputTokens: 100, OutputTokens: 20}

// Call is one tool call inside a response.
type Call struct {
	ID    string
	Name  string
	Input any
}

// Text builds an end_turn response with one text block.
func Text(text string) *llm.TurnResponse {
	return build("end_turn", textBlock(text))
}

// JSON builds an end_turn response whose text block holds v marshalled, as
// structured output does.
func JSON(v any) *llm.TurnResponse {
	b, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("llmtest.JSON: %v", err))
	}
	return Text(string(b))
}

// ToolUse builds a tool_use response with one call.
func ToolUse(id, name string, input any) *llm.TurnResponse {
	return ToolUses(Call{ID: id, Name: name, Input: input})
}

// ToolUses builds a tool_use response with several parallel calls.
func ToolUses(calls ...Call) *llm.TurnResponse {
	blocks := make([]map[string]any, 0, len(calls))
	for _, c := range calls {
		raw, err := json.Marshal(c.Input)
		if err != nil {
			panic(fmt.Sprintf("llmtest.ToolUses: marshal input of %q: %v", c.Name, err))
		}
		if c.Input == nil {
			raw = []byte("{}")
		}
		blocks = append(blocks, map[string]any{
			"type":  "tool_use",
			"id":    c.ID,
			"name":  c.Name,
			"input": json.RawMessage(raw),
		})
	}
	return build("tool_use", blocks...)
}

// Refusal builds a response with stop_reason refusal and no content.
func Refusal() *llm.TurnResponse {
	return build("refusal")
}

// WithUsage sets the usage reported on resp (and on its message) and returns resp.
func WithUsage(resp *llm.TurnResponse, u llm.Usage) *llm.TurnResponse {
	resp.Usage = u
	if resp.Message != nil {
		resp.Message.Usage.InputTokens = u.InputTokens
		resp.Message.Usage.OutputTokens = u.OutputTokens
		resp.Message.Usage.CacheReadInputTokens = u.CacheReadTokens
		resp.Message.Usage.CacheCreationInputTokens = u.CacheWriteTokens
	}
	return resp
}

// WithModel overrides the model on resp (and on its message) and returns resp.
func WithModel(resp *llm.TurnResponse, model string) *llm.TurnResponse {
	resp.Model = model
	if resp.Message != nil {
		resp.Message.Model = anthropic.Model(model)
	}
	return resp
}

// WithFallback marks resp as served by a refusal fallback model.
func WithFallback(resp *llm.TurnResponse, model string) *llm.TurnResponse {
	WithModel(resp, model)
	resp.FellBack = true
	return resp
}

func textBlock(text string) map[string]any {
	return map[string]any{"type": "text", "text": text}
}

func build(stopReason string, blocks ...map[string]any) *llm.TurnResponse {
	if blocks == nil {
		blocks = []map[string]any{}
	}
	doc := map[string]any{
		"id":            "msg_test",
		"type":          "message",
		"role":          "assistant",
		"model":         DefaultModel,
		"content":       blocks,
		"stop_reason":   stopReason,
		"stop_sequence": nil,
		"usage": map[string]any{
			"input_tokens":  0,
			"output_tokens": 0,
		},
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		panic(fmt.Sprintf("llmtest: marshal message: %v", err))
	}
	var msg anthropic.BetaMessage
	if err := json.Unmarshal(raw, &msg); err != nil {
		panic(fmt.Sprintf("llmtest: unmarshal message: %v", err))
	}
	resp := &llm.TurnResponse{Message: &msg, Model: DefaultModel}
	return WithUsage(resp, DefaultUsage)
}
