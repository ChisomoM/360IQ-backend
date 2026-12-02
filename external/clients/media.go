package clients

import (
	"context"
	"errors"
)

// MediaRequest, MediaGenerator and TextCompleter describe a model that is given
// text or a file and answers with text. ContractIQ implements them on
// internal/llm (contracts.NewClaudeAI); captures.FakeAI and the tests use them
// too. Real model calls go through internal/llm and transcription through
// internal/stt.

// MediaRequest is one image, PDF or audio file plus the instruction to apply to it.
type MediaRequest struct {
	MIME   string // sniffed by the caller, e.g. image/jpeg, application/pdf
	Data   []byte
	Prompt string
}

// ErrMediaUnsupported means the media type cannot be read.
var ErrMediaUnsupported = errors.New("media type not supported by this provider")

// MediaGenerator reads files. It is separate from the text-only completion
// interface so callers can fake it in tests.
type MediaGenerator interface {
	GenerateFromMedia(ctx context.Context, req MediaRequest) (string, error)
}

// TextCompleter is a text-only completion.
type TextCompleter interface {
	Complete(ctx context.Context, prompt string) (string, error)
}
