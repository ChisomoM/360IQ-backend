package services

import (
	"bytes"
	"log"
	"os"
	"strings"
	"testing"

	config "backend/pkg"
)

func TestEmailWithoutSMTPNeverLogsTheBody(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)
	s := NewEmailService(&config.Config{})
	secret := "SECRET-LINK-abc123"
	if err := s.SendHTMLEmail("a@example.com", "Hello", "<p>"+secret+"</p>"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), secret) {
		t.Fatalf("body was logged: %s", buf.String())
	}
	if !strings.Contains(buf.String(), "a@example.com") || !strings.Contains(buf.String(), "body_bytes=") {
		t.Fatalf("expected recipient and body size in log: %s", buf.String())
	}
}

func TestBuildMessageWithAttachment(t *testing.T) {
	m := string(buildMessage("f@x.com", "t@x.com", "Signed: Zoë\r\nBcc: evil@x.com", "<p>hi</p>", "text/html",
		[]EmailAttachment{{Name: "a.pdf", ContentType: "application/pdf", Data: []byte("%PDF-1.4")}}))
	if strings.Contains(m, "\r\nBcc:") {
		t.Fatal("a header was injected through the subject")
	}
	for _, want := range []string{"multipart/mixed", "Content-Disposition: attachment", "application/pdf"} {
		if !strings.Contains(m, want) {
			t.Fatalf("missing %q", want)
		}
	}
}
