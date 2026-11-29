package docknow

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ledongthuc/pdf"
)

// File kinds EnsureExtracted knows how to read.
const (
	kindPDF       = "pdf"
	kindPlain     = "plain"  // read from the bytes directly
	kindExtractor = "office" // read through the TextExtractor (services.ExtractionService)
	kindSlides    = "pptx"   // slide text read from the file itself, one page per slide
	kindImage     = "image"  // text read by the model
	kindOther     = ""
)

// Extraction methods stored in DocumentPage.Method.
const (
	MethodPDFText = "pdf_text" // typed page, read from the PDF text layer
	MethodNative  = "native"   // scanned page or image, read by the model
	MethodPending = "pending"  // scanned page or image still waiting for the model
	MethodText    = "text"
	MethodSlides  = "slides"
)

// Tuning values. Exported so callers and tests can see the rules.
const (
	// ScannedMinCharsPerPage: a PDF page whose text layer holds fewer letters
	// and digits than this is treated as scanned.
	ScannedMinCharsPerPage = 20
	// LargeImagePixels: a PDF page carrying at least this many image pixels may
	// hold scanned content, so it is treated as scanned even when it also has
	// typed text. Logos and icons are well below it.
	LargeImagePixels = 500_000
	// MaxPageRunes: long single-text files (txt, csv, docx, xlsx) are split into
	// pages of at most this many runes, at line breaks where possible, so one
	// row stays well under the 1 MB tsvector limit and reads stay small.
	MaxPageRunes = 20000
	// MaxPDFPages is the most pages read natively (the API limit is 600).
	MaxPDFPages = 600
)

// fileKind decides how a file is read, from the stored path, the original file
// name and the first bytes (a PDF is a PDF whatever its name says).
func fileKind(filePath, fileName string, head []byte) string {
	if bytes.HasPrefix(head, []byte("%PDF-")) {
		return kindPDF
	}
	if bytes.HasPrefix(head, []byte("\x89PNG\r\n\x1a\n")) || bytes.HasPrefix(head, []byte("\xff\xd8\xff")) {
		return kindImage
	}
	ext := strings.ToLower(filepath.Ext(filePath))
	if ext == "" {
		ext = strings.ToLower(filepath.Ext(fileName))
	}
	switch ext {
	case ".pdf":
		return kindPDF
	case ".txt", ".text", ".md", ".markdown":
		return kindPlain
	case ".csv", ".docx", ".doc", ".xlsx", ".xls":
		return kindExtractor
	case ".pptx":
		return kindSlides
	case ".png", ".jpg", ".jpeg":
		return kindImage
	}
	return kindOther
}

// mimeFor is the upload MIME type for the Files API.
func mimeFor(kind string) string {
	if kind == kindPDF {
		return "application/pdf"
	}
	return "text/plain"
}

// pageText is one page as read without the model.
type pageText struct {
	Text    string
	Scanned bool // the model has to read this page
}

// pdfPages checks every page on its own: it returns the text layer of each
// (index 0 is page 1) and whether the page is scanned. ledongthuc/pdf can
// panic on malformed files, so panics become errors.
func pdfPages(data []byte) (pages []pageText, err error) {
	defer func() {
		if r := recover(); r != nil {
			pages, err = nil, fmt.Errorf("docknow: pdf parser failed: %v", r)
		}
	}()
	r, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("docknow: read pdf: %w", err)
	}
	n := r.NumPage()
	pages = make([]pageText, n)
	for i := 1; i <= n; i++ {
		p := r.Page(i)
		if p.V.IsNull() {
			pages[i-1] = pageText{Scanned: true}
			continue
		}
		text, err := p.GetPlainText(nil)
		if err != nil {
			text = ""
		}
		text = cleanText(text)
		pages[i-1] = pageText{Text: text, Scanned: pageIsScanned(text, imagePixels(p.Resources(), 0))}
	}
	return pages, nil
}

// imagePixels adds up the pixels of the images a page can draw, including those
// inside form objects. Scans are sometimes cut into strips, so the total counts.
func imagePixels(resources pdf.Value, depth int) int64 {
	var total int64
	objects := resources.Key("XObject")
	for _, name := range objects.Keys() {
		o := objects.Key(name)
		switch o.Key("Subtype").Name() {
		case "Image":
			total += o.Key("Width").Int64() * o.Key("Height").Int64()
		case "Form":
			if depth < 3 {
				total += imagePixels(o.Key("Resources"), depth+1)
			}
		}
	}
	return total
}

// pageIsScanned decides for one page: too little typed text, or a picture large
// enough to carry content the text layer does not have.
func pageIsScanned(text string, pixels int64) bool {
	return meaningfulRunes(text) < ScannedMinCharsPerPage || pixels >= LargeImagePixels
}

// meaningfulRunes counts letters and digits.
func meaningfulRunes(s string) int {
	n := 0
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			n++
		}
	}
	return n
}

// cleanText makes text safe for a PostgreSQL text column: valid UTF-8, no NUL
// bytes, Windows line endings normalised.
func cleanText(s string) string {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "�")
	}
	s = strings.ReplaceAll(s, "\x00", "")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return s
}

// splitText cuts text into pages of at most max runes, preferring to cut after
// a line break in the second half of the window. Empty or blank text gives no
// pages.
func splitText(text string, max int) []string {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	if max <= 0 {
		max = MaxPageRunes
	}
	runes := []rune(text)
	var out []string
	for len(runes) > 0 {
		if len(runes) <= max {
			out = append(out, string(runes))
			break
		}
		cut := max
		for i := max; i > max/2; i-- {
			if runes[i-1] == '\n' {
				cut = i
				break
			}
		}
		out = append(out, string(runes[:cut]))
		runes = runes[cut:]
	}
	return out
}
