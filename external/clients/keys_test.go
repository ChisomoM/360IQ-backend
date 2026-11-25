package clients

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

func TestClientsWithoutKeyReportNotConfigured(t *testing.T) {
	for name, c := range map[string]interface {
		Complete(context.Context, string) (string, error)
	}{"claude": NewClaudeClient("", "m"), "gemini": NewGeminiClient("", "m")} {
		if _, err := c.Complete(context.Background(), "hi"); !errors.Is(err, ErrNotConfigured) {
			t.Errorf("%s: want ErrNotConfigured, got %v", name, err)
		}
	}
}

func TestNoHardcodedKeysInClients(t *testing.T) {
	re := regexp.MustCompile(`sk-ant-[A-Za-z0-9_-]{10,}|AIza[0-9A-Za-z_-]{20,}`)
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if f == "keys_test.go" {
			continue
		}
		b, _ := os.ReadFile(f)
		if re.Match(b) {
			t.Errorf("%s contains what looks like an API key", f)
		}
	}
}
