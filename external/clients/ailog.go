package clients

import (
	"context"
	"errors"
	"log"
	"net/url"
	"os"
	"sync"
)

var (
	aiLogger  *log.Logger
	aiLogOnce sync.Once
)

// getAILogger returns a file-backed logger that writes to logs/ai_chat.log.
// Falls back to stdout if the file cannot be opened.
func getAILogger() *log.Logger {
	aiLogOnce.Do(func() {
		if err := os.MkdirAll("logs", 0755); err == nil {
			f, err := os.OpenFile("logs/ai_chat.log", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
			if err == nil {
				aiLogger = log.New(f, "", log.LstdFlags)
				return
			}
		}
		aiLogger = log.New(os.Stdout, "[AI-LOG] ", log.LstdFlags)
	})
	return aiLogger
}

type sensitiveKey struct{}

// WithSensitive marks a call as carrying personal data (lead captures). The
// clients then never write provider response bodies to the AI log, because an
// error body or a half-parsed answer can contain the extracted content.
func WithSensitive(ctx context.Context) context.Context {
	return context.WithValue(ctx, sensitiveKey{}, true)
}

func isSensitive(ctx context.Context) bool {
	v, _ := ctx.Value(sensitiveKey{}).(bool)
	return v
}

// logAIFailure writes a failed call to the AI log. For sensitive calls only the
// size of the response is recorded.
func logAIFailure(ctx context.Context, provider, model, detail string) {
	if isSensitive(ctx) {
		getAILogger().Printf("provider=%s model=%s result=error response=<withheld %d bytes>", provider, model, len(detail))
		return
	}
	getAILogger().Printf("provider=%s model=%s result=error response=%s", provider, model, detail)
}

// sanitizeHTTPError drops the request URL from a transport error. The Gemini
// URL carries the API key in its query string and url.Error prints it.
func sanitizeHTTPError(err error) string {
	var ue *url.Error
	if errors.As(err, &ue) {
		return ue.Op + ": " + ue.Err.Error()
	}
	return err.Error()
}
