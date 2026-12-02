package esign

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/go-pdf/fpdf"
	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// pdfConf is a relaxed configuration: real-world PDFs often break the spec in
// small ways that do not matter for stamping.
func pdfConf() *model.Configuration {
	c := model.NewDefaultConfiguration()
	c.ValidationMode = model.ValidationRelaxed
	return c
}

// PageCount returns the number of pages of a PDF, or an error if it cannot be read.
func PageCount(data []byte) (int, error) {
	return api.PageCount(bytes.NewReader(data), pdfConf())
}

// Stamp is one filled field to draw on a page.
type Stamp struct {
	Page       int
	X, Y, W, H float64 // 0-1 fractions of the page, from the top left
	Image      []byte  // PNG; when set, Text is ignored
	Text       string
}

// CertRow is one line of the audit trail on the certificate page.
type CertRow struct {
	When   time.Time
	Event  string
	Who    string
	IP     string
	Device string
	Method string
	Hash   string
}

// CertSigner is one recipient on the certificate page.
type CertSigner struct {
	Name, Email, Role, Status, Method, IP string
	At                                    *time.Time
}

// Certificate describes the completion certificate appended to the sealed PDF.
type Certificate struct {
	EnvelopeID   string
	Title        string
	Sender       string
	Organisation string
	OriginalHash string
	Completed    time.Time
	Signers      []CertSigner
	Events       []CertRow
	Agreed       []AgreedText
	VerifyURL    string
}

// CertificatePDF draws the certificate alone, as a companion page (A4).
func CertificatePDF(c Certificate) ([]byte, error) {
	return buildCertificate(c, types.Dim{Width: 595.28, Height: 841.89})
}

// SealPDF draws the stamps on the original pages, appends the certificate
// pages, and embeds the audit trail as JSON. It returns the sealed file.
func SealPDF(original []byte, stamps []Stamp, cert Certificate, auditJSON []byte) ([]byte, error) {
	conf := pdfConf()
	dims, err := api.PageDims(bytes.NewReader(original), conf)
	if err != nil {
		return nil, fmt.Errorf("reading pages: %w", err)
	}
	if len(dims) == 0 {
		return nil, errors.New("the PDF has no pages")
	}
	stamped := original
	if len(stamps) > 0 {
		overlay, err := buildOverlay(dims, stamps)
		if err != nil {
			return nil, err
		}
		wm, err := api.PDFMultiWatermarkForReadSeeker(bytes.NewReader(overlay), 1, 1, "position:c, scalefactor:1 abs, rotation:0, opacity:1", true, false, types.POINTS)
		if err != nil {
			return nil, fmt.Errorf("stamp: %w", err)
		}
		var out bytes.Buffer
		if err := api.AddWatermarks(bytes.NewReader(original), &out, nil, wm, pdfConf()); err != nil {
			return nil, fmt.Errorf("stamping fields: %w", err)
		}
		stamped = out.Bytes()
	}
	certPDF, err := buildCertificate(cert, dims[0])
	if err != nil {
		return nil, err
	}
	var merged bytes.Buffer
	if err := api.MergeRaw([]io.ReadSeeker{bytes.NewReader(stamped), bytes.NewReader(certPDF)}, &merged, false, pdfConf()); err != nil {
		return nil, fmt.Errorf("adding the certificate: %w", err)
	}
	ctx, err := api.ReadValidateAndOptimize(bytes.NewReader(merged.Bytes()), pdfConf())
	if err != nil {
		return nil, fmt.Errorf("reading the merged file: %w", err)
	}
	now := cert.Completed
	if err := ctx.AddAttachment(model.Attachment{Reader: bytes.NewReader(auditJSON), ID: "audit-trail.json", Desc: "Signing audit trail", ModTime: &now}, false); err != nil {
		return nil, fmt.Errorf("attaching the audit trail: %w", err)
	}
	var final bytes.Buffer
	if err := api.Write(ctx, &final, pdfConf()); err != nil {
		return nil, fmt.Errorf("writing the sealed file: %w", err)
	}
	return final.Bytes(), nil
}

// buildOverlay makes one transparent page per original page, the same size,
// with the stamps drawn on it.
func buildOverlay(dims []types.Dim, stamps []Stamp) ([]byte, error) {
	pdf := fpdf.NewCustom(&fpdf.InitType{UnitStr: "pt", Size: fpdf.SizeType{Wd: dims[0].Width, Ht: dims[0].Height}})
	pdf.SetAutoPageBreak(false, 0)
	pdf.SetMargins(0, 0, 0)
	tr := pdf.UnicodeTranslatorFromDescriptor("")
	byPage := map[int][]Stamp{}
	for _, s := range stamps {
		byPage[s.Page] = append(byPage[s.Page], s)
	}
	for i, d := range dims {
		orient := "P"
		if d.Width > d.Height {
			orient = "L"
		}
		pdf.AddPageFormat(orient, fpdf.SizeType{Wd: d.Width, Ht: d.Height})
		for j, s := range byPage[i+1] {
			x, y, w, h := s.X*d.Width, s.Y*d.Height, s.W*d.Width, s.H*d.Height
			if len(s.Image) > 0 {
				name := fmt.Sprintf("p%d_%d", i+1, j)
				info := pdf.RegisterImageOptionsReader(name, fpdf.ImageOptions{ImageType: "PNG", ReadDpi: false}, bytes.NewReader(s.Image))
				if info == nil || pdf.Err() {
					return nil, fmt.Errorf("a signature image could not be read: %v", pdf.Error())
				}
				// keep the image's proportions inside the box
				iw, ih := info.Extent()
				if iw > 0 && ih > 0 {
					scale := minf(w/iw, h/ih)
					dw, dh := iw*scale, ih*scale
					pdf.ImageOptions(name, x+(w-dw)/2, y+(h-dh)/2, dw, dh, false, fpdf.ImageOptions{ImageType: "PNG"}, 0, "")
				}
				continue
			}
			size := minf(h*0.7, 12)
			if size < 6 {
				size = 6
			}
			pdf.SetFont("Helvetica", "", size)
			pdf.SetTextColor(20, 20, 20)
			pdf.SetXY(x, y)
			pdf.CellFormat(w, h, tr(s.Text), "", 0, "LM", false, 0, "")
		}
	}
	var buf bytes.Buffer
	if err := pdf.Output(&buf); err != nil {
		return nil, fmt.Errorf("drawing fields: %w", err)
	}
	return buf.Bytes(), nil
}

func minf(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

// buildCertificate draws the completion certificate.
func buildCertificate(c Certificate, size types.Dim) ([]byte, error) {
	w, h := size.Width, size.Height
	if w > h { // the certificate is always portrait
		w, h = h, w
	}
	if w < 400 {
		w, h = 595.28, 841.89
	}
	pdf := fpdf.NewCustom(&fpdf.InitType{UnitStr: "pt", Size: fpdf.SizeType{Wd: w, Ht: h}})
	tr := pdf.UnicodeTranslatorFromDescriptor("")
	m := 48.0
	pdf.SetMargins(m, m, m)
	pdf.SetAutoPageBreak(true, m)
	pdf.SetFooterFunc(func() {
		pdf.SetY(-30)
		pdf.SetFont("Helvetica", "", 7)
		pdf.SetTextColor(120, 120, 120)
		pdf.CellFormat(0, 10, tr("Envelope "+c.EnvelopeID+" - certificate page "+fmt.Sprint(pdf.PageNo())), "", 0, "C", false, 0, "")
	})
	pdf.AddPage()
	cw := w - 2*m

	pdf.SetFont("Helvetica", "B", 16)
	pdf.SetTextColor(20, 20, 20)
	pdf.CellFormat(cw, 22, "Certificate of completion", "", 1, "L", false, 0, "")
	pdf.SetFont("Helvetica", "", 9)
	pdf.SetTextColor(80, 80, 80)
	pdf.MultiCell(cw, 12, tr("This page is part of the sealed document. It records who took part, how each person was verified, and every event in the signing, with the time, IP address and device."), "", "L", false)
	pdf.Ln(8)

	kv := func(k, v string) {
		pdf.SetFont("Helvetica", "B", 9)
		pdf.SetTextColor(60, 60, 60)
		pdf.CellFormat(120, 13, tr(k), "", 0, "L", false, 0, "")
		pdf.SetFont("Helvetica", "", 9)
		pdf.SetTextColor(20, 20, 20)
		pdf.MultiCell(cw-120, 13, tr(v), "", "L", false)
	}
	kv("Document", c.Title)
	if c.Organisation != "" {
		kv("Sent by", c.Sender+" ("+c.Organisation+")")
	} else {
		kv("Sent by", c.Sender)
	}
	kv("Envelope", c.EnvelopeID)
	kv("Completed", certTime(c.Completed, false))
	kv("Original SHA-256", c.OriginalHash)
	pdf.Ln(10)

	section := func(t string) {
		pdf.SetFont("Helvetica", "B", 11)
		pdf.SetTextColor(20, 20, 20)
		pdf.CellFormat(cw, 18, tr(t), "B", 1, "L", false, 0, "")
		pdf.Ln(4)
	}
	section("People")
	for _, s := range c.Signers {
		pdf.SetFont("Helvetica", "B", 9)
		pdf.SetTextColor(20, 20, 20)
		pdf.MultiCell(cw, 12, tr(fmt.Sprintf("%s <%s> - %s", s.Name, s.Email, s.Role)), "", "L", false)
		pdf.SetFont("Helvetica", "", 8)
		pdf.SetTextColor(70, 70, 70)
		at := ""
		if s.At != nil {
			at = certTime(*s.At, false)
		}
		line := s.Status
		if at != "" {
			line += " on " + at
		}
		if s.Method != "" {
			line += " - verified by " + s.Method
		}
		if s.IP != "" {
			line += " - IP " + s.IP
		}
		pdf.MultiCell(cw, 11, tr(line), "", "L", false)
		pdf.Ln(4)
	}
	if len(c.Agreed) > 0 {
		pdf.Ln(6)
		section("What was agreed")
		for _, a := range c.Agreed {
			label := "Consent to sign electronically"
			if a.Kind == "PRIVACY" {
				label = "Privacy notice"
			}
			pdf.SetFont("Helvetica", "B", 8)
			pdf.SetTextColor(20, 20, 20)
			pdf.MultiCell(cw, 11, tr(label+" ("+a.Version+")"), "", "L", false)
			pdf.SetFont("Helvetica", "", 8)
			pdf.SetTextColor(60, 60, 60)
			if a.Text != "" {
				pdf.MultiCell(cw, 10, tr(a.Text), "", "L", false)
			}
			pdf.SetFont("Helvetica", "", 7)
			pdf.SetTextColor(110, 110, 110)
			pdf.MultiCell(cw, 10, tr("SHA-256 of the text: "+a.SHA256), "", "L", false)
			pdf.Ln(4)
		}
	}
	pdf.Ln(6)
	section("Audit trail")
	for _, e := range c.Events {
		pdf.SetFont("Helvetica", "B", 8)
		pdf.SetTextColor(20, 20, 20)
		pdf.MultiCell(cw, 11, tr(certTime(e.When, true)+"  "+e.Event+"  "+e.Who), "", "L", false)
		pdf.SetFont("Helvetica", "", 7)
		pdf.SetTextColor(90, 90, 90)
		var parts []string
		if e.Method != "" {
			parts = append(parts, "verification: "+e.Method)
		}
		if e.IP != "" {
			parts = append(parts, "IP: "+e.IP)
		}
		if e.Device != "" {
			parts = append(parts, "device: "+clipRunes(e.Device, 90))
		}
		if e.Hash != "" {
			parts = append(parts, "document SHA-256: "+e.Hash)
		}
		if len(parts) > 0 {
			pdf.MultiCell(cw, 10, tr(strings.Join(parts, "  |  ")), "", "L", false)
		}
		pdf.Ln(3)
	}
	pdf.Ln(6)
	pdf.SetFont("Helvetica", "", 8)
	pdf.SetTextColor(80, 80, 80)
	pdf.MultiCell(cw, 11, tr("The full audit trail is attached to this PDF as audit-trail.json. The SHA-256 of this sealed file is recorded by 360IQ; any change to the file changes that hash."), "", "L", false)
	if c.VerifyURL != "" {
		pdf.Ln(2)
		pdf.MultiCell(cw, 11, tr("To check that a copy is this exact sealed file, open "+c.VerifyURL+" and drop the PDF in."), "", "L", false)
	}

	var buf bytes.Buffer
	if err := pdf.Output(&buf); err != nil {
		return nil, fmt.Errorf("drawing the certificate: %w", err)
	}
	return buf.Bytes(), nil
}

func clipRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "..."
}

// SHA256Hex is the hex SHA-256 of data.
func SHA256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// SealMAC is the HMAC-SHA256 of the envelope id and the final hash, keyed with
// the server secret. It proves the hash was recorded by this server.
func SealMAC(key []byte, envelopeID, finalHash string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(envelopeID + "|" + finalHash))
	return hex.EncodeToString(m.Sum(nil))
}

// DecodePNGDataURL returns the bytes of a PNG data URL.
func DecodePNGDataURL(s string) ([]byte, error) {
	const p = "data:image/png;base64,"
	if !strings.HasPrefix(s, p) {
		return nil, errors.New("the signature must be a PNG image")
	}
	b, err := base64.StdEncoding.DecodeString(s[len(p):])
	if err != nil {
		return nil, errors.New("the signature image could not be read")
	}
	if len(b) < 8 || !bytes.Equal(b[:8], []byte("\x89PNG\r\n\x1a\n")) {
		return nil, errors.New("the signature must be a PNG image")
	}
	return b, nil
}

// certZone is the business time zone. The certificate shows times there, with
// the offset written out, so a reader in Zambia sees the time they signed and
// anyone else can still convert it.
var certZone = func() *time.Location {
	if l, err := time.LoadLocation("Africa/Lusaka"); err == nil {
		return l
	}
	return time.FixedZone("CAT", 2*60*60)
}()

func certTime(t time.Time, seconds bool) string {
	layout := "2 Jan 2006, 15:04 (UTC-07:00)"
	if seconds {
		layout = "2 Jan 2006, 15:04:05 (UTC-07:00)"
	}
	return t.In(certZone).Format(layout)
}
