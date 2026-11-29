package stt

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestWhisperSuccessAndFields(t *testing.T) {
	var gotModel, gotLang, gotFormat, gotFile, gotAuth, gotPath string
	var gotData []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("parse: %v", err)
		}
		gotModel = r.FormValue("model")
		gotLang = r.FormValue("language")
		gotFormat = r.FormValue("response_format")
		f, h, err := r.FormFile("file")
		if err != nil {
			t.Errorf("file: %v", err)
		} else {
			gotFile = h.Filename
			gotData, _ = io.ReadAll(f)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"text":" hello world ","language":"en","duration":3.5,"segments":[{"start":0,"end":1.5,"text":" hello"},{"start":1.5,"end":3.5,"text":" world"}]}`))
	}))
	defer srv.Close()

	w := NewWhisper(WhisperConfig{BaseURL: srv.URL + "/", Model: "m1", APIKey: "k"})
	tr, err := w.Transcribe(context.Background(), Audio{MIME: "audio/webm;codecs=opus", Data: []byte("abc"), Language: "en"})
	if err != nil {
		t.Fatal(err)
	}
	if tr.Text != "hello world" || tr.Language != "en" || tr.Model != "m1" || tr.Duration != 3500*time.Millisecond {
		t.Fatalf("bad transcript: %+v", tr)
	}
	if len(tr.Segments) != 2 || tr.Segments[1].Start != 1500*time.Millisecond || tr.Segments[1].End != 3500*time.Millisecond || tr.Segments[0].Text != "hello" {
		t.Fatalf("bad segments: %+v", tr.Segments)
	}
	if gotPath != "/v1/audio/transcriptions" || gotModel != "m1" || gotLang != "en" || gotFormat != "verbose_json" || gotAuth != "Bearer k" {
		t.Fatalf("bad request: %q %q %q %q %q", gotPath, gotModel, gotLang, gotFormat, gotAuth)
	}
	if !strings.HasSuffix(gotFile, ".webm") || string(gotData) != "abc" {
		t.Fatalf("bad file: %q %q", gotFile, gotData)
	}
}

func TestWhisperFileExtensions(t *testing.T) {
	cases := map[string]string{
		"audio/mp4": ".m4a", "audio/mpeg": ".mp3", "audio/wav": ".wav", "audio/ogg": ".ogg",
	}
	for m, want := range cases {
		if got := extForMIME(m); got != want {
			t.Errorf("%s: got %s want %s", m, got, want)
		}
	}
}

func TestWhisperOmitsLanguageWhenEmpty(t *testing.T) {
	var hasLang bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseMultipartForm(1 << 20)
		_, hasLang = r.MultipartForm.Value["language"]
		_, _ = w.Write([]byte(`{"text":"x"}`))
	}))
	defer srv.Close()
	if _, err := NewWhisper(WhisperConfig{BaseURL: srv.URL}).Transcribe(context.Background(), Audio{MIME: "audio/wav", Data: []byte("a")}); err != nil {
		t.Fatal(err)
	}
	if hasLang {
		t.Fatal("language should be omitted")
	}
}

func TestWhisperNoSpeech(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"text":"  \n ","segments":[]}`))
	}))
	defer srv.Close()
	_, err := NewWhisper(WhisperConfig{BaseURL: srv.URL}).Transcribe(context.Background(), Audio{MIME: "audio/wav", Data: []byte("a")})
	if !errors.Is(err, ErrNoSpeech) {
		t.Fatalf("got %v", err)
	}
}

func TestWhisperTooLarge(t *testing.T) {
	called := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }))
	defer srv.Close()
	w := NewWhisper(WhisperConfig{BaseURL: srv.URL, MaxBytes: 4})
	_, err := w.Transcribe(context.Background(), Audio{MIME: "audio/wav", Data: []byte("12345")})
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("got %v", err)
	}
	if called {
		t.Fatal("request must not be sent")
	}
}

func TestWhisperUnavailable(t *testing.T) {
	w := NewWhisper(WhisperConfig{})
	if w.Available() {
		t.Fatal("should be unavailable")
	}
	if _, err := w.Transcribe(context.Background(), Audio{Data: []byte("a")}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("got %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := srv.URL
	srv.Close()
	w = NewWhisper(WhisperConfig{BaseURL: url})
	if !w.Available() {
		t.Fatal("should be available")
	}
	if _, err := w.Transcribe(context.Background(), Audio{MIME: "audio/wav", Data: []byte("a")}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("server down: got %v", err)
	}
}

func TestWhisperServerErrors(t *testing.T) {
	status := http.StatusInternalServerError
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte("secret transcript text"))
	}))
	defer srv.Close()
	w := NewWhisper(WhisperConfig{BaseURL: srv.URL})

	_, err := w.Transcribe(context.Background(), Audio{MIME: "audio/wav", Data: []byte("a")})
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("500: got %v", err)
	}

	status = http.StatusBadRequest
	_, err = w.Transcribe(context.Background(), Audio{MIME: "audio/wav", Data: []byte("a")})
	if err == nil || errors.Is(err, ErrUnavailable) || !strings.Contains(err.Error(), "400") || strings.Contains(err.Error(), "secret") {
		t.Fatalf("400: got %v", err)
	}
}
