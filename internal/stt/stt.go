// Package stt is the speech-to-text port. 360IQ reasons with Claude only;
// transcription is a separate concern served by a self-hosted Whisper server on
// CPU (faster-whisper, int8) behind this interface.
//
// Ownership (Wave 1): stt.go is the contract and changes only through the lead.
// Everything else in this package belongs to P6.
package stt

import (
	"context"
	"errors"
	"time"
)

var (
	// ErrUnavailable means no transcription server is configured or reachable.
	ErrUnavailable = errors.New("speech-to-text is not available")
	// ErrNoSpeech means the audio contained no recognisable speech.
	ErrNoSpeech = errors.New("no speech found in the recording")
	// ErrTooLarge means the audio exceeds the configured size or length limit.
	ErrTooLarge = errors.New("recording is too large to transcribe")
)

// Audio is one recording. Data is never logged.
type Audio struct {
	MIME     string // e.g. audio/webm, audio/mp4, audio/mpeg, audio/wav
	Data     []byte
	Language string // optional hint, ISO 639-1 (e.g. "en"); empty lets the server detect
}

// Segment is a timed piece of the transcript.
type Segment struct {
	Start time.Duration
	End   time.Duration
	Text  string
}

// Transcript is the result of a transcription.
type Transcript struct {
	Text     string
	Segments []Segment
	Language string
	Duration time.Duration
	Model    string
}

// Transcriber turns audio into text.
type Transcriber interface {
	Transcribe(ctx context.Context, a Audio) (*Transcript, error)
	// Available reports whether a server is configured, so the app can hide
	// voice capture when it is not.
	Available() bool
}
