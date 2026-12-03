package esign

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"testing"
	"time"

	"github.com/go-pdf/fpdf"
	"github.com/pdfcpu/pdfcpu/pkg/api"
)

func samplePDF(t *testing.T, pages int) []byte {
	t.Helper()
	pdf := fpdf.New("P", "pt", "A4", "")
	pdf.SetFont("Helvetica", "", 12)
	for i := 0; i < pages; i++ {
		pdf.AddPage()
		pdf.Cell(100, 20, "Agreement page")
	}
	var b bytes.Buffer
	if err := pdf.Output(&b); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func samplePNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 120, 40))
	for x := 10; x < 110; x++ {
		img.Set(x, 20, color.NRGBA{0, 0, 0, 255})
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestSealPDF(t *testing.T) {
	orig := samplePDF(t, 2)
	n, err := PageCount(orig)
	if err != nil || n != 2 {
		t.Fatalf("page count %d %v", n, err)
	}
	now := time.Now()
	out, err := SealPDF(orig, []Stamp{
		{Page: 2, X: 0.1, Y: 0.8, W: 0.3, H: 0.06, Image: samplePNG(t)},
		{Page: 2, X: 0.5, Y: 0.8, W: 0.3, H: 0.04, Text: "Zoë Banda"},
	}, Certificate{EnvelopeID: "env", Title: "Agreement", Sender: "Ann", OriginalHash: SHA256Hex(orig), Completed: now,
		Signers: []CertSigner{{Name: "Zoë", Email: "z@example.com", Role: "Signer", Status: "Signed", At: &now}},
		Events:  []CertRow{{When: now, Event: "SIGNED", Who: "Zoë", IP: "1.2.3.4", Device: "Mozilla", Method: "EMAIL_CODE", Hash: "abc"}},
	}, []byte(`{"events":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	n, err = PageCount(out)
	if err != nil || n < 3 {
		t.Fatalf("sealed page count %d %v", n, err)
	}
	atts, err := api.Attachments(bytes.NewReader(out), pdfConf())
	if err != nil || len(atts) != 1 || atts[0].FileName != "audit-trail.json" {
		t.Fatalf("attachments %+v %v", atts, err)
	}
	if p := os.Getenv("ESIGN_SEAL_OUT"); p != "" {
		_ = os.WriteFile(p, out, 0o644)
	}
}

func TestCertificateTimesAreInZambiaWithTheOffset(t *testing.T) {
	at := time.Date(2026, 12, 2, 4, 1, 30, 0, time.UTC)
	if got := certTime(at, false); got != "2 Dec 2026, 06:01 (UTC+02:00)" {
		t.Errorf("certTime = %q", got)
	}
	if got := certTime(at, true); got != "2 Dec 2026, 06:01:30 (UTC+02:00)" {
		t.Errorf("certTime with seconds = %q", got)
	}
}

// Review point 12: after the seal key is rotated, documents sealed with the
// old key still check out (when it is kept in ESIGN_SEAL_OLD_KEYS), a seal
// never matches under the wrong key id, and an unknown key id fails.
func TestSealKeyRotationKeepsOldSealsValid(t *testing.T) {
	old := NewKeys("jwt", "k1", "first-seal-key-0123456789", "")
	mac, id := old.Seal("env-1", "hash-1")
	if id != "k1" || mac == "" {
		t.Fatalf("seal = %q %q", mac, id)
	}
	rotated := NewKeys("jwt", "k2", "second-seal-key-0123456789", "k1:first-seal-key-0123456789")
	if !rotated.SealValid("k1", "env-1", "hash-1", mac) {
		t.Error("a seal made with the old key still checks out after rotation")
	}
	if rotated.SealValid("k2", "env-1", "hash-1", mac) {
		t.Error("a seal must not match under another key id")
	}
	if rotated.SealValid("k1", "env-1", "other-hash", mac) {
		t.Error("a changed file must not check out")
	}
	forgot := NewKeys("jwt", "k2", "second-seal-key-0123456789", "")
	if forgot.SealValid("k1", "env-1", "hash-1", mac) {
		t.Error("an unknown key id cannot vouch for a seal")
	}
	if NewKeys("jwt", "k1", "too-short", "").CanSeal() {
		t.Error("a key under 16 characters is not accepted")
	}
}
