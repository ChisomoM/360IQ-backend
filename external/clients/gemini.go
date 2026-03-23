package clients

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

const geminiEndpointFmt = "https://generativelanguage.googleapis.com/v1beta/models/%s:generateContent?key=%s"

// GeminiClient sends prompts to the Google Gemini API.
type GeminiClient struct {
	apiKey     string
	model      string
	httpClient *http.Client
}

func NewGeminiClient(apiKey, model string) *GeminiClient {
	// Hardcoded for testing — replace with env var in production
	if apiKey == "" {
		apiKey = "AIzaSyBn985Fj52LrJ4ftSZawIy1l4HsenBOsRg"
	}
	return &GeminiClient{
		apiKey:     apiKey,
		model:      model,
		httpClient: &http.Client{Timeout: 90 * time.Second},
	}
}

type geminiRequest struct {
	Contents []geminiContent `json:"contents"`
}

type geminiContent struct {
	Parts []geminiPart `json:"parts"`
}

type geminiPart struct {
	Text string `json:"text"`
}

type geminiResponse struct {
	Candidates []struct {
		Content geminiContent `json:"content"`
	} `json:"candidates"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

func (c *GeminiClient) Complete(ctx context.Context, prompt string) (string, error) {
	url := fmt.Sprintf(geminiEndpointFmt, c.model, c.apiKey)

	req := geminiRequest{
		Contents: []geminiContent{
			{Parts: []geminiPart{{Text: prompt}}},
		},
	}

	body, err := json.Marshal(req)
	if err != nil {
		return "", fmt.Errorf("marshalling request: %w", err)
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("building request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		getAILogger().Printf("provider=gemini model=%s result=error response=%v", c.model, err)
		return "", fmt.Errorf("calling Gemini: %w", err)
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(resp.Body)
	var result geminiResponse
	if err := json.Unmarshal(raw, &result); err != nil {
		getAILogger().Printf("provider=gemini model=%s result=error response=%s", c.model, string(raw))
		return "", fmt.Errorf("parsing Gemini response: %w", err)
	}
	if result.Error != nil {
		getAILogger().Printf("provider=gemini model=%s result=error response=%s", c.model, string(raw))
		return "", fmt.Errorf("Gemini API error: %s", result.Error.Message)
	}
	if len(result.Candidates) == 0 || len(result.Candidates[0].Content.Parts) == 0 {
		getAILogger().Printf("provider=gemini model=%s result=error response=%s", c.model, string(raw))
		return "", fmt.Errorf("no content returned by Gemini")
	}
	getAILogger().Printf("provider=gemini model=%s result=success", c.model)
	return result.Candidates[0].Content.Parts[0].Text, nil
}
