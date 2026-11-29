package docknow

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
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
	pages, err := pdfPages(data)
	if err != nil {
		t.Fatalf("pdfPages: %v", err)
	}
	if len(pages) != 2 {
		t.Fatalf("want 2 pages, got %d", len(pages))
	}
	if !strings.Contains(pages[0].Text, "Lusaka") || !strings.Contains(pages[1].Text, "thirty") {
		t.Fatalf("unexpected text: %+v", pages)
	}
	if pages[0].Scanned || pages[1].Scanned {
		t.Fatal("typed pages must not count as scanned")
	}
}

func TestPDFPagesChecksEachPage(t *testing.T) {
	pages, err := pdfPages(makePDF([]string{"Zambezi supply contract page one", "", "Payment within thirty days"}))
	if err != nil {
		t.Fatalf("pdfPages: %v", err)
	}
	if len(pages) != 3 || pages[0].Scanned || !pages[1].Scanned || pages[2].Scanned {
		t.Fatalf("only the middle page is scanned: %+v", pages)
	}
}

func TestPDFPagesBadInput(t *testing.T) {
	if _, err := pdfPages([]byte("%PDF-1.4 not really")); err == nil {
		t.Fatal("want an error for a broken PDF")
	}
}

func TestPageIsScanned(t *testing.T) {
	enough := strings.Repeat("a", ScannedMinCharsPerPage)
	cases := []struct {
		name   string
		text   string
		pixels int64
		want   bool
	}{
		{"blank", "  \n ", 0, true},
		{"only symbols", strings.Repeat(". - ", 50), 0, true},
		{"just under threshold", enough[1:], 0, true},
		{"typed", enough, 0, false},
		{"typed with a logo", enough, 40_000, false},
		{"typed over a scan", enough, LargeImagePixels, true},
	}
	for _, c := range cases {
		if got := pageIsScanned(c.text, c.pixels); got != c.want {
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
		{"documents/x.png", "", nil, kindImage},
		{"documents/x.JPEG", "", nil, kindImage},
		{"documents/x", "", []byte("\xff\xd8\xff\xe0"), kindImage},
		{"documents/x.pptx", "", nil, kindSlides},
		{"documents/x.zip", "", nil, kindOther},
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

func TestReadNativeSelectedPages(t *testing.T) {
	fake := llmtest.New()
	fake.Push(nativeReply(nativePage{2, "Scanned page two"}, nativePage{5, "Scanned page five"}, nativePage{3, "not asked for"}), nil)
	s := &Service{LLM: fake}
	meta := callMeta("tenant-a", [16]byte{1}, FeatureExtract)
	pages, err := s.readNativePages(context.Background(), meta, nativeSource{Data: []byte("%PDF-1.4")}, []int{2, 5, 7})
	if err != nil {
		t.Fatalf("readNativePages: %v", err)
	}
	// page 7 was not returned, so it is left out and stays pending
	if len(pages) != 2 || pages[2] != "Scanned page two" || pages[5] != "Scanned page five" {
		t.Fatalf("pages: %v", pages)
	}
	reqs := fake.Requests()
	if len(reqs) != 1 {
		t.Fatalf("want 1 call (3 pages fit one batch), got %d", len(reqs))
	}
	if p := reqs[0].Messages[0].OfUser.Content[1].OfText.Text; !strings.Contains(p, "2, 5, 7") {
		t.Fatalf("prompt: %q", p)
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
	pages, err := s.readNative(context.Background(), llm.CallMeta{}, nativeSource{FileID: "file_9"})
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
	// two pages were cut off, so each is asked for on its own
	fake.Push(nativeReply(nativePage{1, "one"}), nil)
	fake.Push(nativeReply(nativePage{2, "two"}), nil)
	s := &Service{LLM: fake}
	pages, err := s.readNativePages(context.Background(), llm.CallMeta{}, nativeSource{Data: []byte("x")}, []int{1, 2})
	if err != nil {
		t.Fatalf("readNativePages: %v", err)
	}
	if len(pages) != 2 || pages[2] != "two" {
		t.Fatalf("pages: %v", pages)
	}
	if n := len(fake.Requests()); n != 3 {
		t.Fatalf("want a retry in smaller batches, got %d calls", n)
	}
}

func TestReadNativeNotConfigured(t *testing.T) {
	s := &Service{LLM: llmtest.New().SetConfigured(false)}
	_, err := s.readNative(context.Background(), llm.CallMeta{}, nativeSource{Data: []byte("x")})
	if !errors.Is(err, ErrNotExtracted) {
		t.Fatalf("want ErrNotExtracted, got %v", err)
	}
	s = &Service{}
	if _, err := s.readNativePages(context.Background(), llm.CallMeta{}, nativeSource{Data: []byte("x")}, []int{1}); !errors.Is(err, ErrNotExtracted) {
		t.Fatalf("nil client: want ErrNotExtracted, got %v", err)
	}
}

func TestReadNativeModelError(t *testing.T) {
	fake := llmtest.New().PushError(llm.KindRetryable, errors.New("overloaded"))
	s := &Service{LLM: fake}
	_, err := s.readNative(context.Background(), llm.CallMeta{}, nativeSource{Data: []byte("x")})
	if llm.KindOf(err) != llm.KindRetryable {
		t.Fatalf("want retryable error kept, got %v", err)
	}
}

// makePPTX builds the parts of a presentation the reader uses. order lists the
// slide file numbers in presentation order.
func makePPTX(t *testing.T, slides map[int]string, order []int) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name, body string) {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	var ids, rels strings.Builder
	for i, n := range order {
		fmt.Fprintf(&ids, `<p:sldId id="%d" r:id="rId%d"/>`, 256+i, n)
		fmt.Fprintf(&rels, `<Relationship Id="rId%d" Target="slides/slide%d.xml"/>`, n, n)
	}
	add("ppt/presentation.xml", `<p:presentation xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><p:sldIdLst>`+ids.String()+`</p:sldIdLst></p:presentation>`)
	add("ppt/_rels/presentation.xml.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`+rels.String()+`</Relationships>`)
	for n, text := range slides {
		add(fmt.Sprintf("ppt/slides/slide%d.xml", n), `<p:sld xmlns:p="http://schemas.openxmlformats.org/presentationml/2006/main" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main"><p:txBody><a:p><a:r><a:t>`+text+`</a:t></a:r></a:p></p:txBody></p:sld>`)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestPPTXPagesInPresentationOrder(t *testing.T) {
	data := makePPTX(t, map[int]string{1: "Second shown", 2: "First shown"}, []int{2, 1})
	pages, err := pptxPages(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 2 || pages[0] != "First shown" || pages[1] != "Second shown" {
		t.Fatalf("pages: %q", pages)
	}
	if pages, err := pptxPages(makePPTX(t, map[int]string{1: ""}, []int{1})); err != nil || pages != nil {
		t.Fatalf("a deck with no text gives no pages: %q %v", pages, err)
	}
	if _, err := pptxPages([]byte("not a zip")); err == nil {
		t.Fatal("want an error for a broken file")
	}
}

func makePNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestPrepareImage(t *testing.T) {
	small := makePNG(t, 40, 30)
	got, mt, err := prepareImage(small)
	if err != nil || mt != "image/png" || !bytes.Equal(got, small) {
		t.Fatalf("a small image is sent as it is: %s %v", mt, err)
	}
	got, mt, err = prepareImage(makePNG(t, imageMaxEdge+400, 100))
	if err != nil || mt != "image/jpeg" {
		t.Fatalf("a wide image is scaled: %s %v", mt, err)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(got))
	if err != nil || cfg.Width > imageMaxEdge {
		t.Fatalf("width %d %v", cfg.Width, err)
	}
	if _, _, err := prepareImage([]byte("GIF89a....")); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("gif: %v", err)
	}
}

func TestReadImage(t *testing.T) {
	fake := llmtest.New()
	fake.Push(llmtest.JSON(map[string]any{"text": "Invoice 42"}), nil)
	s := &Service{LLM: fake}
	pages, err := s.readImage(context.Background(), callMeta("tenant-a", [16]byte{1}, FeatureExtract), makePNG(t, 20, 20))
	if err != nil || len(pages) != 1 || pages[0] != "Invoice 42" {
		t.Fatalf("pages %q %v", pages, err)
	}
	r := fake.Requests()[0]
	if r.Role != llm.RoleExtract || r.OutputSchema == nil || r.Messages[0].OfUser.Content[0].OfImage == nil {
		t.Fatalf("request: %+v", r)
	}
	s = &Service{}
	if _, err := s.readImage(context.Background(), llm.CallMeta{}, makePNG(t, 2, 2)); !errors.Is(err, ErrNotExtracted) {
		t.Fatalf("nil client: %v", err)
	}
}
