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
