package clients

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"
)

const claudeEndpoint = "https://api.anthropic.com/v1/messages"
const claudeAPIVersion = "2023-06-01"

// ClaudeClient sends prompts to the Anthropic Claude Messages API.
type ClaudeClient struct {
	apiKey     string
	model      string
	httpClient *http.Client
}

func NewClaudeClient(apiKey, model string) *ClaudeClient {
	// Hardcoded for testing — replace with env var in production
	if apiKey == "" || apiKey == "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" {
		apiKey = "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"
	}
	return &ClaudeClient{
		apiKey:     apiKey,
		model:      model,
		httpClient: &http.Client{Timeout: 90 * time.Second},
	}
}

type claudeRequest struct {
	Model     string          `json:"model"`
	MaxTokens int             `json:"max_tokens"`
	Messages  []claudeMessage `json:"messages"`
}

type claudeMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type claudeResponse struct {
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	Error *struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func (c *ClaudeClient) Complete(ctx context.Context, prompt string) (string, error) {
	log.Printf("[Claude] Sending request to %s (model=%s, apiKeyLen=%d)", claudeEndpoint, c.model, len(c.apiKey))
	req := claudeRequest{
		Model:     c.model,
		MaxTokens: 4096,
		Messages:  []claudeMessage{{Role: "user", Content: prompt}},
	}

	body, err := json.Marshal(req)
	if err != nil {
		return "", fmt.Errorf("marshalling request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, claudeEndpoint, bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("building request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("x-api-key", c.apiKey)
	httpReq.Header.Set("anthropic-version", claudeAPIVersion)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		log.Printf("[Claude] HTTP error: %v", err)
		getAILogger().Printf("provider=claude model=%s result=error response=%v", c.model, err)
		return "", fmt.Errorf("calling Claude: %w", err)
	}
	defer resp.Body.Close()
	log.Printf("[Claude] Response status: %d", resp.StatusCode)

	raw, _ := io.ReadAll(resp.Body)
	var result claudeResponse
	if err := json.Unmarshal(raw, &result); err != nil {
		getAILogger().Printf("provider=claude model=%s result=error response=%s", c.model, string(raw))
		return "", fmt.Errorf("parsing Claude response: %w", err)
	}

	if result.Error != nil {
		getAILogger().Printf("provider=claude model=%s result=error response=%s", c.model, string(raw))
		return "", fmt.Errorf("Claude API error: %s", result.Error.Message)
	}

	for _, block := range result.Content {
		if block.Type == "text" {
			getAILogger().Printf("provider=claude model=%s result=success", c.model)
			return block.Text, nil
		}
	}

	getAILogger().Printf("provider=claude model=%s result=error response=%s", c.model, string(raw))
	return "", fmt.Errorf("no text content in Claude response")
}
