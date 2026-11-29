package handlers

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"backend/internal/llm"

	"github.com/labstack/echo/v4"
)

func TestRespondAIError(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		status     int
		retryAfter bool
	}{
		{"not configured", &llm.Error{Kind: llm.KindNotConfigured, Err: errors.New("no key")}, http.StatusServiceUnavailable, false},
		{"refusal", fmt.Errorf("AI summarize: %w", &llm.Error{Kind: llm.KindRefusal, Err: errors.New("refused")}), http.StatusUnprocessableEntity, false},
		{"retryable", &llm.Error{Kind: llm.KindRetryable, Err: errors.New("overloaded")}, http.StatusServiceUnavailable, true},
		{"fatal", &llm.Error{Kind: llm.KindFatal, Err: errors.New("SECRET provider body")}, http.StatusInternalServerError, false},
		{"plain error", errors.New("SECRET plain"), http.StatusInternalServerError, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := echo.New()
			rec := httptest.NewRecorder()
			c := e.NewContext(httptest.NewRequest(http.MethodPost, "/", nil), rec)

			if err := respondAIError(c, tc.err, "AI summarization failed"); err != nil {
				t.Fatal(err)
			}
			if rec.Code != tc.status {
				t.Fatalf("status %d, want %d", rec.Code, tc.status)
			}
			if got := rec.Header().Get("Retry-After") != ""; got != tc.retryAfter {
				t.Fatalf("Retry-After present=%v, want %v", got, tc.retryAfter)
			}
			if strings.Contains(rec.Body.String(), "SECRET") {
				t.Fatalf("provider detail leaked: %s", rec.Body.String())
			}
		})
	}
}
