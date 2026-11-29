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
	kindOther     = ""
)

// Extraction methods stored in DocumentPage.Method.
const (
	MethodPDFText = "pdf_text"
	MethodNative  = "native"
	MethodText    = "text"
)

// Tuning values. Exported so callers and tests can see the rules.
const (
	// ScannedMinCharsPerPage: a PDF whose text layer averages fewer letters and
	// digits per page than this is treated as scanned and read natively.
	ScannedMinCharsPerPage = 20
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

// pdfPages returns the text layer of each page (index 0 is page 1) and the
// page count. ledongthuc/pdf can panic on malformed files, so panics become
// errors.
func pdfPages(data []byte) (pages []string, n int, err error) {
	defer func() {
		if r := recover(); r != nil {
			pages, n, err = nil, 0, fmt.Errorf("docknow: pdf parser failed: %v", r)
		}
	}()
	r, err := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, 0, fmt.Errorf("docknow: read pdf: %w", err)
	}
	n = r.NumPage()
	pages = make([]string, n)
	for i := 1; i <= n; i++ {
		p := r.Page(i)
		if p.V.IsNull() {
			continue
		}
		text, err := p.GetPlainText(nil)
		if err != nil {
			continue
		}
		pages[i-1] = cleanText(text)
	}
	return pages, n, nil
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

// looksScanned reports whether a PDF text layer is too thin to use: no pages,
// or fewer than ScannedMinCharsPerPage letters and digits per page on average.
func looksScanned(pages []string) bool {
	if len(pages) == 0 {
		return true
	}
	total := 0
	for _, p := range pages {
		total += meaningfulRunes(p)
	}
	return total < ScannedMinCharsPerPage*len(pages)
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
