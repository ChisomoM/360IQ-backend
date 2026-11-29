package stt

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strings"
	"time"
)

const (
	defaultWhisperTimeout  = 180 * time.Second
	defaultWhisperMaxBytes = int64(25 << 20)
	// DefaultWhisperModel is a CPU-friendly multilingual faster-whisper model.
	DefaultWhisperModel = "Systran/faster-whisper-small"
	// maxResponseBytes caps how much of the server reply is read.
	maxResponseBytes = 8 << 20
)

// WhisperConfig configures the Whisper client. Zero values get defaults,
// except BaseURL: empty means the transcriber is unavailable.
type WhisperConfig struct {
	BaseURL  string
	Model    string
	APIKey   string
	Timeout  time.Duration
	MaxBytes int64
}

// Whisper talks to an OpenAI-compatible transcription server (e.g. Speaches).
type Whisper struct {
	baseURL  string
	model    string
	apiKey   string
	maxBytes int64
	client   *http.Client
}

var _ Transcriber = (*Whisper)(nil)

// NewWhisper builds a Whisper client, applying defaults.
func NewWhisper(cfg WhisperConfig) *Whisper {
	if cfg.Timeout <= 0 {
		cfg.Timeout = defaultWhisperTimeout
	}
	if cfg.MaxBytes <= 0 {
		cfg.MaxBytes = defaultWhisperMaxBytes
	}
	if strings.TrimSpace(cfg.Model) == "" {
		cfg.Model = DefaultWhisperModel
	}
	return &Whisper{
		baseURL:  strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/"),
		model:    cfg.Model,
		apiKey:   cfg.APIKey,
		maxBytes: cfg.MaxBytes,
		client:   &http.Client{Timeout: cfg.Timeout},
	}
}

// Available reports whether a server URL is configured.
func (w *Whisper) Available() bool { return w != nil && w.baseURL != "" }

type verboseResponse struct {
	Text     string  `json:"text"`
	Language string  `json:"language"`
	Duration float64 `json:"duration"`
	Segments []struct {
		Start float64 `json:"start"`
		End   float64 `json:"end"`
		Text  string  `json:"text"`
	} `json:"segments"`
}

// Transcribe sends the audio to the server and maps the reply.
func (w *Whisper) Transcribe(ctx context.Context, a Audio) (*Transcript, error) {
	if !w.Available() {
		return nil, ErrUnavailable
	}
	if int64(len(a.Data)) > w.maxBytes {
		return nil, ErrTooLarge
	}

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("file", "audio"+extForMIME(a.MIME))
	if err != nil {
		return nil, fmt.Errorf("whisper: build request: %w", err)
	}
	if _, err := fw.Write(a.Data); err != nil {
		return nil, fmt.Errorf("whisper: build request: %w", err)
	}
	_ = mw.WriteField("model", w.model)
	if a.Language != "" {
		_ = mw.WriteField("language", a.Language)
	}
	_ = mw.WriteField("response_format", "verbose_json")
	if err := mw.Close(); err != nil {
		return nil, fmt.Errorf("whisper: build request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.baseURL+"/v1/audio/transcriptions", &body)
	if err != nil {
		return nil, fmt.Errorf("whisper: build request: %w", err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if w.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+w.apiKey)
	}

	resp, err := w.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		// Connection refused, DNS failure, timeout: the server is not usable.
		// The wrapped cause is a transport error and carries no audio.
		return nil, fmt.Errorf("whisper: request failed: %w", errors.Join(ErrUnavailable, err))
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 500 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		return nil, fmt.Errorf("whisper: server status %d: %w", resp.StatusCode, ErrUnavailable)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		return nil, fmt.Errorf("whisper: server returned status %d", resp.StatusCode)
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("whisper: read response: %w", errors.Join(ErrUnavailable, err))
	}
	if len(raw) > maxResponseBytes {
		return nil, errors.New("whisper: response too large")
	}
	var vr verboseResponse
	if err := json.Unmarshal(raw, &vr); err != nil {
		// Do not include the payload: it holds transcript text.
		return nil, errors.New("whisper: invalid response body")
	}

	text := strings.TrimSpace(vr.Text)
	if text == "" {
		return nil, ErrNoSpeech
	}
	t := &Transcript{
		Text:     text,
		Language: vr.Language,
		Duration: secs(vr.Duration),
		Model:    w.model,
	}
	for _, s := range vr.Segments {
		st := strings.TrimSpace(s.Text)
		if st == "" {
			continue
		}
		t.Segments = append(t.Segments, Segment{Start: secs(s.Start), End: secs(s.End), Text: st})
	}
	return t, nil
}

func secs(f float64) time.Duration { return time.Duration(f * float64(time.Second)) }

// extForMIME maps an audio MIME type to a file extension the server can use
// to pick a decoder.
func extForMIME(m string) string {
	base, _, err := mime.ParseMediaType(m)
	if err != nil {
		base = strings.ToLower(strings.TrimSpace(m))
	}
	switch base {
	case "audio/webm", "video/webm":
		return ".webm"
	case "audio/mp4", "audio/m4a", "audio/x-m4a", "audio/aac", "video/mp4":
		return ".m4a"
	case "audio/mpeg", "audio/mp3":
		return ".mp3"
	case "audio/wav", "audio/x-wav", "audio/wave":
		return ".wav"
	case "audio/ogg", "audio/opus":
		return ".ogg"
	case "audio/flac", "audio/x-flac":
		return ".flac"
	}
	return ".webm"
}
