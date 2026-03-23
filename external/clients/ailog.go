package clients

import (
	"log"
	"os"
	"sync"
)

var (
	aiLogger    *log.Logger
	aiLogOnce   sync.Once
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
