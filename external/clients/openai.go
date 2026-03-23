package clients

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"go.uber.org/zap"
)

const openAIEndpoint = "https://api.openai.com/v1/chat/completions"

// OpenAIClient sends prompts to the OpenAI Chat Completions API.
type OpenAIClient struct {
	apiKey     string
	model      string
	httpClient *http.Client
	logger     *zap.SugaredLogger
}

func NewOpenAIClient(apiKey, model string, logger *zap.SugaredLogger) *OpenAIClient {
	return &OpenAIClient{
		apiKey:     apiKey,
		model:      model,
		httpClient: &http.Client{Timeout: 90 * time.Second},
		logger:     logger,
	}
}

type openAIRequest struct {
	Model    string          `json:"model"`
	Messages []openAIMessage `json:"messages"`
}

type openAIMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type openAIResponse struct {
	Choices []struct {
		Message openAIMessage `json:"message"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func (c *OpenAIClient) Complete(ctx context.Context, prompt string) (string, error) {
	req := openAIRequest{
		Model:    c.model,
		Messages: []openAIMessage{{Role: "user", Content: prompt}},
	}

	body, err := json.Marshal(req)
	if err != nil {
		return "", fmt.Errorf("marshalling request: %w", err)
	}

	c.logger.Infow("Preparing OpenAI request",
		"endpoint", openAIEndpoint,
		"model", c.model,
		"prompt_length", len(prompt),
	)

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, openAIEndpoint, bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("building request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Authorization", "Bearer "+c.apiKey)

	// Log request details
	c.logger.Infow("OpenAI request details",
		"method", httpReq.Method,
		"url", httpReq.URL.String(),
		"headers", map[string]string{
			"Content-Type":  httpReq.Header.Get("Content-Type"),
			"Authorization": fmt.Sprintf("Bearer %s...(key length: %d)", c.apiKey[:min(10, len(c.apiKey))], len(c.apiKey)),
		},
		"request_body", string(body),
	)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		c.logger.Errorw("OpenAI request failed",
			"error", err.Error(),
			"endpoint", openAIEndpoint,
		)
		return "", fmt.Errorf("calling OpenAI: %w", err)
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(resp.Body)
	c.logger.Infow("OpenAI response received",
		"status_code", resp.StatusCode,
		"response_body", string(raw),
	)

	var result openAIResponse
	if err := json.Unmarshal(raw, &result); err != nil {
		return "", fmt.Errorf("parsing OpenAI response: %w", err)
	}
	if result.Error != nil {
		c.logger.Errorw("OpenAI API error",
			"error_message", result.Error.Message,
		)
		return "", fmt.Errorf("OpenAI API error: %s", result.Error.Message)
	}
	if len(result.Choices) == 0 {
		return "", fmt.Errorf("no choices returned by OpenAI")
	}
	return result.Choices[0].Message.Content, nil
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
