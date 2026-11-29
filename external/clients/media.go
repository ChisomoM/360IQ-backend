package clients

import "errors"

// MediaRequest and ErrMediaUnsupported describe the media a scripted model fake
// receives. Their only users are captures.FakeAI and the capture tests. Real
// model calls go through internal/llm and transcription through internal/stt.

// MediaRequest is one image or audio file plus the instruction to apply to it.
type MediaRequest struct {
	MIME   string // sniffed by the caller, e.g. image/jpeg, audio/webm
	Data   []byte
	Prompt string
}

// ErrMediaUnsupported means the media type cannot be read.
var ErrMediaUnsupported = errors.New("media type not supported by this provider")

// MediaGenerator reads images and audio. It is separate from the text-only
// completion client so callers can fake it in tests.
type MediaGenerator interface {
	GenerateFromMedia(ctx context.Context, req MediaRequest) (string, error)
}

const (
	mediaTimeout     = 90 * time.Second
	maxMediaResponse = 2 << 20
)

// ---- Gemini ----

type geminiMediaPart struct {
	Text       string            `json:"text,omitempty"`
	InlineData *geminiInlineData `json:"inline_data,omitempty"`
}

type geminiInlineData struct {
	MimeType string `json:"mime_type"`
	Data     string `json:"data"`
}

// GenerateFromMedia sends the file inline with the prompt and returns the model text.
// The key travels in a header and neither the request nor the answer is logged.
func (c *GeminiClient) GenerateFromMedia(ctx context.Context, req MediaRequest) (string, error) {
	body, err := json.Marshal(map[string]interface{}{
		"contents": []map[string]interface{}{{"parts": []geminiMediaPart{
			{Text: req.Prompt},
			{InlineData: &geminiInlineData{MimeType: req.MIME, Data: base64.StdEncoding.EncodeToString(req.Data)}},
		}}},
		"generationConfig": map[string]interface{}{"temperature": 0, "responseMimeType": "application/json"},
	})
	if err != nil {
		return "", fmt.Errorf("marshalling request: %w", err)
	}
	endpoint := fmt.Sprintf("https://generativelanguage.googleapis.com/v1beta/models/%s:generateContent", c.model)
	ctx, cancel := context.WithTimeout(ctx, mediaTimeout)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", errors.New("building request")
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("x-goog-api-key", c.apiKey)
	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		logAIFailure(ctx, "gemini", c.model, sanitizeHTTPError(err))
		return "", fmt.Errorf("calling Gemini: %s", sanitizeHTTPError(err))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxMediaResponse))
	var out geminiResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		logAIFailure(ctx, "gemini", c.model, string(raw))
		return "", fmt.Errorf("parsing Gemini response (status %d)", resp.StatusCode)
	}
	if out.Error != nil {
		logAIFailure(ctx, "gemini", c.model, out.Error.Message)
		return "", fmt.Errorf("Gemini API error (status %d)", resp.StatusCode)
	}
	if len(out.Candidates) == 0 || len(out.Candidates[0].Content.Parts) == 0 {
		logAIFailure(ctx, "gemini", c.model, "no content")
		return "", errors.New("no content returned by Gemini")
	}
	getAILogger().Printf("provider=gemini model=%s kind=media result=success", c.model)
	return out.Candidates[0].Content.Parts[0].Text, nil
}

// ---- Claude (images only) ----

var claudeImageTypes = map[string]bool{"image/jpeg": true, "image/png": true, "image/webp": true, "image/gif": true}

// GenerateFromMedia reads an image or a PDF. The Claude API takes no audio here, so
// audio returns ErrMediaUnsupported and the caller moves to the next provider.
func (c *ClaudeClient) GenerateFromMedia(ctx context.Context, req MediaRequest) (string, error) {
	mime := strings.ToLower(req.MIME)
	block := map[string]interface{}{"type": "image", "source": map[string]string{"type": "base64", "media_type": req.MIME, "data": base64.StdEncoding.EncodeToString(req.Data)}}
	maxTokens := 2048
	switch {
	case claudeImageTypes[mime]:
	case mime == "application/pdf":
		// a scanned contract: the whole document, read page by page, needs a longer answer
		block["type"] = "document"
		maxTokens = 16000
	default:
		return "", ErrMediaUnsupported
	}
	body, err := json.Marshal(map[string]interface{}{
		"model": c.model, "max_tokens": maxTokens,
		"messages": []map[string]interface{}{{"role": "user", "content": []map[string]interface{}{
			block,
			{"type": "text", "text": req.Prompt},
		}}},
	})
	if err != nil {
		return "", fmt.Errorf("marshalling request: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, mediaTimeout)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, claudeEndpoint, bytes.NewReader(body))
	if err != nil {
		return "", errors.New("building request")
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("x-api-key", c.apiKey)
	httpReq.Header.Set("anthropic-version", claudeAPIVersion)
	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		logAIFailure(ctx, "claude", c.model, sanitizeHTTPError(err))
		return "", fmt.Errorf("calling Claude: %s", sanitizeHTTPError(err))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxMediaResponse))
	var out claudeResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		logAIFailure(ctx, "claude", c.model, string(raw))
		return "", fmt.Errorf("parsing Claude response (status %d)", resp.StatusCode)
	}
	if out.Error != nil {
		logAIFailure(ctx, "claude", c.model, out.Error.Message)
		return "", fmt.Errorf("Claude API error (status %d)", resp.StatusCode)
	}
	for _, b := range out.Content {
		if b.Type == "text" {
			getAILogger().Printf("provider=claude model=%s kind=media result=success", c.model)
			return b.Text, nil
		}
	}
	logAIFailure(ctx, "claude", c.model, "no text")
	return "", errors.New("no text content in Claude response")
}

// ---- CaptureAI: the configured provider, text and media ----

// TextCompleter is the text-only completion interface the existing clients implement.
type TextCompleter interface {
	Complete(ctx context.Context, prompt string) (string, error)
}

// AIConfig names the provider settings for CaptureIQ. A provider with no key is not used.
type AIConfig struct {
	Provider    string // "gemini" | "claude" | "" (gemini first)
	GeminiKey   string
	ClaudeKey   string
	GeminiModel string
	ClaudeModel string
}

// CaptureAI runs CaptureIQ's text and media calls on the configured provider and
// falls back to the other configured provider. Calls are marked sensitive so
// nothing from them reaches the AI log.
type CaptureAI struct {
	text  []TextCompleter
	media []MediaGenerator
	audio bool
}

// AudioCapable reports whether a configured provider can read audio (Gemini can; Claude cannot).
func (a *CaptureAI) AudioCapable() bool { return a.audio }

// NewCaptureAI returns nil when no provider has a key. Unlike NewGeminiClient and
// NewClaudeClient it never substitutes a built-in key.
func NewCaptureAI(cfg AIConfig) *CaptureAI {
	ai := &CaptureAI{}
	addGemini := func() {
		if cfg.GeminiKey == "" {
			return
		}
		g := &GeminiClient{apiKey: cfg.GeminiKey, model: cfg.GeminiModel, httpClient: &http.Client{Timeout: mediaTimeout}}
		ai.text = append(ai.text, g)
		ai.media = append(ai.media, g)
		ai.audio = true
	}
	addClaude := func() {
		if cfg.ClaudeKey == "" {
			return
		}
		c := &ClaudeClient{apiKey: cfg.ClaudeKey, model: cfg.ClaudeModel, httpClient: &http.Client{Timeout: mediaTimeout}}
		ai.text = append(ai.text, c)
		ai.media = append(ai.media, c)
	}
	if strings.EqualFold(cfg.Provider, "claude") {
		addClaude()
		addGemini()
	} else {
		addGemini()
		addClaude()
	}
	if len(ai.text) == 0 {
		return nil
	}
	return ai
}

// Complete tries each configured provider in order.
func (a *CaptureAI) Complete(ctx context.Context, prompt string) (string, error) {
	ctx = WithSensitive(ctx)
	var last error
	for _, c := range a.text {
		out, err := c.Complete(ctx, prompt)
		if err == nil {
			return out, nil
		}
		last = err
	}
	return "", last
}

// GenerateFromMedia tries each provider that supports the media type.
func (a *CaptureAI) GenerateFromMedia(ctx context.Context, req MediaRequest) (string, error) {
	ctx = WithSensitive(ctx)
	last := ErrMediaUnsupported
	for _, m := range a.media {
		out, err := m.GenerateFromMedia(ctx, req)
		if err == nil {
			return out, nil
		}
		if !errors.Is(err, ErrMediaUnsupported) {
			last = err
		}
	}
	return "", last
}
