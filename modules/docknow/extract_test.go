package docknow

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"backend/internal/llm"
	"backend/internal/llm/llmtest"
)

// makePDF builds a small valid PDF with one page per entry. An empty entry is
// a page with no text layer (like a scanned page).
func makePDF(pages []string) []byte {
	var objs []string
	n := len(pages)
	// 1 catalog, 2 pages, 3 font, then per page: page object, content stream.
	kids := make([]string, n)
	for i := range pages {
		kids[i] = fmt.Sprintf("%d 0 R", 4+2*i)
	}
	objs = append(objs,
		"<< /Type /Catalog /Pages 2 0 R >>",
		fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(kids, " "), n),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
	)
	for i, text := range pages {
		stream := ""
		if text != "" {
			stream = fmt.Sprintf("BT /F1 12 Tf 72 712 Td (%s) Tj ET", text)
		}
		objs = append(objs,
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 3 0 R >> >> /Contents %d 0 R >>", 5+2*i),
			fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream),
		)
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objs))
	for i, o := range objs {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)
	return b.Bytes()
}

func TestPDFPagesReadsTextLayer(t *testing.T) {
	data := makePDF([]string{"Lusaka supply contract page one", "Payment terms are thirty days"})
	pages, n, err := pdfPages(data)
	if err != nil {
		t.Fatalf("pdfPages: %v", err)
	}
	if n != 2 || len(pages) != 2 {
		t.Fatalf("want 2 pages, got n=%d len=%d", n, len(pages))
	}
	if !strings.Contains(pages[0], "Lusaka") || !strings.Contains(pages[1], "thirty") {
		t.Fatalf("unexpected text: %q", pages)
	}
	if looksScanned(pages) {
		t.Fatal("text PDF must not look scanned")
	}
}

func TestPDFPagesBadInput(t *testing.T) {
	if _, _, err := pdfPages([]byte("%PDF-1.4 not really")); err == nil {
		t.Fatal("want an error for a broken PDF")
	}
}

func TestLooksScanned(t *testing.T) {
	cases := []struct {
		name  string
		pages []string
		want  bool
	}{
		{"no pages", nil, true},
		{"all blank", []string{"", "  \n "}, true},
		{"only symbols", []string{strings.Repeat(". - ", 50)}, true},
		{"just under threshold", []string{strings.Repeat("a", ScannedMinCharsPerPage-1)}, true},
		{"at threshold", []string{strings.Repeat("a", ScannedMinCharsPerPage)}, false},
		{"average over pages", []string{strings.Repeat("a", 2*ScannedMinCharsPerPage), ""}, false},
		{"average under", []string{strings.Repeat("a", ScannedMinCharsPerPage), "", ""}, true},
	}
	for _, c := range cases {
		if got := looksScanned(c.pages); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}

func TestSplitText(t *testing.T) {
	if got := splitText("  \n", 10); got != nil {
		t.Fatalf("blank text: want no pages, got %q", got)
	}
	if got := splitText("short", 10); len(got) != 1 || got[0] != "short" {
		t.Fatalf("short text: %q", got)
	}
	// Cuts after a line break in the second half of the window.
	got := splitText("aaaaaaa\nbbbbbbbbbb", 10)
	if len(got) != 2 || got[0] != "aaaaaaa\n" || got[1] != "bbbbbbbbbb" {
		t.Fatalf("line break cut: %q", got)
	}
	// No line break: hard cut at max runes, multi-byte runes kept whole.
	got = splitText(strings.Repeat("é", 25), 10)
	if len(got) != 3 || got[0] != strings.Repeat("é", 10) || got[2] != strings.Repeat("é", 5) {
		t.Fatalf("hard cut: %q", got)
	}
	if strings.Join(got, "") != strings.Repeat("é", 25) {
		t.Fatal("split must not lose text")
	}
}

func TestCleanText(t *testing.T) {
	if got := cleanText("a\x00b\r\nc\xff"); got != "ab\nc�" {
		t.Fatalf("cleanText: %q", got)
	}
}

func TestFileKind(t *testing.T) {
	cases := []struct {
		path, name string
		head       []byte
		want       string
	}{
		{"documents/x.pdf", "a.pdf", nil, kindPDF},
		{"documents/x.PDF", "", nil, kindPDF},
		{"documents/x", "scan.bin", []byte("%PDF-1.7"), kindPDF},
		{"documents/x.txt", "", nil, kindPlain},
		{"documents/x.docx", "", nil, kindExtractor},
		{"documents/x.csv", "", nil, kindExtractor},
		{"documents/x.png", "", nil, kindOther},
		{"documents/x", "notes.md", nil, kindPlain},
	}
	for _, c := range cases {
		if got := fileKind(c.path, c.name, c.head); got != c.want {
			t.Errorf("%s/%s: got %q want %q", c.path, c.name, got, c.want)
		}
	}
}

type nativePage struct {
	Page int    `json:"page"`
	Text string `json:"text"`
}

func nativeReply(pages ...nativePage) *llm.TurnResponse {
	return llmtest.JSON(map[string]any{"pages": pages})
}

func TestReadNativeKnownPages(t *testing.T) {
	fake := llmtest.New()
	fake.Push(nativeReply(nativePage{1, "Scanned page one"}, nativePage{2, "Scanned page two"}, nativePage{9, "out of range"}), nil)
	s := &Service{LLM: fake}
	meta := callMeta("tenant-a", [16]byte{1}, FeatureExtract)
	pages, err := s.readNative(context.Background(), meta, nativeSource{Data: []byte("%PDF-1.4")}, 3)
	if err != nil {
		t.Fatalf("readNative: %v", err)
	}
	if len(pages) != 3 || pages[0] != "Scanned page one" || pages[1] != "Scanned page two" || pages[2] != "" {
		t.Fatalf("pages: %q", pages)
	}
	reqs := fake.Requests()
	if len(reqs) != 1 {
		t.Fatalf("want 1 call (3 pages fit one batch), got %d", len(reqs))
	}
	r := reqs[0]
	if r.Role != llm.RoleExtract || r.Meta.Feature != FeatureExtract || !r.Meta.Sensitive || r.Meta.TenantID != "tenant-a" || r.OutputSchema == nil {
		t.Fatalf("request meta: %+v", r)
	}
	doc := r.Messages[0].OfUser.Content[0].OfDocument
	if doc == nil || doc.Source.OfBase64 == nil {
		t.Fatal("want an inline base64 document block")
	}
	if doc.Citations.Enabled.Valid() && doc.Citations.Enabled.Value {
		t.Fatal("citations must be off when structured output is used")
	}
	if fake.Remaining() != 0 {
		t.Fatal("unused scripted turns")
	}
}

func TestReadNativeUnknownPageCountBatches(t *testing.T) {
	fake := llmtest.New()
	first := make([]nativePage, nativeBatchPages)
	for i := range first {
		first[i] = nativePage{i + 1, fmt.Sprintf("p%d", i+1)}
	}
	fake.Push(nativeReply(first...), nil)
	fake.Push(nativeReply(nativePage{21, "p21"}, nativePage{22, "p22"}), nil)
	s := &Service{LLM: fake}
	pages, err := s.readNative(context.Background(), llm.CallMeta{}, nativeSource{FileID: "file_9"}, 0)
	if err != nil {
		t.Fatalf("readNative: %v", err)
	}
	if len(pages) != 22 || pages[21] != "p22" {
		t.Fatalf("want 22 pages, got %d", len(pages))
	}
	reqs := fake.Requests()
	if len(reqs) != 2 {
		t.Fatalf("want 2 calls, got %d", len(reqs))
	}
	if src := reqs[1].Messages[0].OfUser.Content[0].OfDocument.Source.OfFile; src == nil || src.FileID != "file_9" {
		t.Fatal("want a file_id document block")
	}
	prompt := reqs[1].Messages[0].OfUser.Content[1].OfText.Text
	if !strings.Contains(prompt, "pages 21 to 40") {
		t.Fatalf("second batch prompt: %q", prompt)
	}
}

func TestReadNativeHalvesBatchOnTruncation(t *testing.T) {
	fake := llmtest.New()
	cut := llmtest.Text(`{"pages":[{"page":1,"text":"lo`)
	cut.Message.StopReason = "max_tokens"
	fake.Push(cut, nil)
	fake.Push(nativeReply(nativePage{1, "one"}, nativePage{2, "two"}), nil)
	s := &Service{LLM: fake}
	pages, err := s.readNative(context.Background(), llm.CallMeta{}, nativeSource{Data: []byte("x")}, 2)
	if err != nil {
		t.Fatalf("readNative: %v", err)
	}
	if len(pages) != 2 || pages[1] != "two" {
		t.Fatalf("pages: %q", pages)
	}
	if n := len(fake.Requests()); n != 2 {
		t.Fatalf("want a retry, got %d calls", n)
	}
}

func TestReadNativeNotConfigured(t *testing.T) {
	s := &Service{LLM: llmtest.New().SetConfigured(false)}
	_, err := s.readNative(context.Background(), llm.CallMeta{}, nativeSource{Data: []byte("x")}, 1)
	if !errors.Is(err, ErrNotExtracted) {
		t.Fatalf("want ErrNotExtracted, got %v", err)
	}
	s = &Service{}
	if _, err := s.readNative(context.Background(), llm.CallMeta{}, nativeSource{Data: []byte("x")}, 1); !errors.Is(err, ErrNotExtracted) {
		t.Fatalf("nil client: want ErrNotExtracted, got %v", err)
	}
}

func TestReadNativeModelError(t *testing.T) {
	fake := llmtest.New().PushError(llm.KindRetryable, errors.New("overloaded"))
	s := &Service{LLM: fake}
	_, err := s.readNative(context.Background(), llm.CallMeta{}, nativeSource{Data: []byte("x")}, 1)
	if llm.KindOf(err) != llm.KindRetryable {
		t.Fatalf("want retryable error kept, got %v", err)
	}
}

func TestBucketName(t *testing.T) {
	if b, err := bucketName(" Tenant_One "); err != nil || b != "tenant-one" {
		t.Fatalf("got %q %v", b, err)
	}
	if _, err := bucketName("ab"); err == nil {
		t.Fatal("short name must fail")
	}
}
