package clients

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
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

// ErrNotConfigured is returned by Complete when no API key was supplied.
var ErrNotConfigured = errors.New("AI provider is not configured: no API key set")

// NewClaudeClient never substitutes a built-in key. Without a key the client
// is still returned (startup must not crash) and Complete reports
// ErrNotConfigured.
func NewClaudeClient(apiKey, model string) *ClaudeClient {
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
	if strings.TrimSpace(c.apiKey) == "" {
		return "", fmt.Errorf("Claude: %w", ErrNotConfigured)
	}
	log.Printf("[Claude] Sending request to %s (model=%s)", claudeEndpoint, c.model)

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
		log.Printf("[Claude] HTTP error: %s", sanitizeHTTPError(err))
		logAIFailure(ctx, "claude", c.model, sanitizeHTTPError(err))
		return "", fmt.Errorf("calling Claude: %s", sanitizeHTTPError(err))
	}
	defer resp.Body.Close()
	log.Printf("[Claude] Response status: %d", resp.StatusCode)

	raw, _ := io.ReadAll(resp.Body)
	var result claudeResponse
	if err := json.Unmarshal(raw, &result); err != nil {
		logAIFailure(ctx, "claude", c.model, string(raw))
		return "", fmt.Errorf("parsing Claude response: %w", err)
	}

	if result.Error != nil {
		logAIFailure(ctx, "claude", c.model, string(raw))
		return "", fmt.Errorf("Claude API error: %s", result.Error.Message)
	}

	for _, block := range result.Content {
		if block.Type == "text" {
			getAILogger().Printf("provider=claude model=%s result=success", c.model)
			return block.Text, nil
		}
	}

	logAIFailure(ctx, "claude", c.model, string(raw))
	return "", fmt.Errorf("no text content in Claude response")
}
