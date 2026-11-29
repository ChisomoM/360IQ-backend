package docknow

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const (
	// pptxMaxEntry and pptxMaxTotal bound the unzipped XML read from one file,
	// so a small hostile archive cannot exhaust memory.
	pptxMaxEntry = 20 << 20
	pptxMaxTotal = 100 << 20
	// pptxMaxSlideRunes keeps one slide well under the tsvector limit.
	pptxMaxSlideRunes = 100000
)

var pptxSlideName = regexp.MustCompile(`^ppt/slides/slide(\d+)\.xml$`)

// pptxPages returns the text of each slide in presentation order (index 0 is
// slide 1). Speaker notes and text inside pictures are not read. A file with no
// text on any slide gives no pages.
func pptxPages(data []byte) ([]string, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("docknow: read pptx: %w", err)
	}
	files := make(map[string]*zip.File, len(zr.File))
	for _, f := range zr.File {
		files[f.Name] = f
	}
	total := 0
	read := func(name string) ([]byte, error) {
		f, ok := files[name]
		if !ok {
			return nil, fmt.Errorf("docknow: read pptx: %s is missing", name)
		}
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("docknow: read pptx: %w", err)
		}
		defer rc.Close()
		b, err := io.ReadAll(io.LimitReader(rc, pptxMaxEntry+1))
		if err != nil {
			return nil, fmt.Errorf("docknow: read pptx: %w", err)
		}
		total += len(b)
		if len(b) > pptxMaxEntry || total > pptxMaxTotal {
			return nil, ErrTooLarge
		}
		return b, nil
	}

	names := slideOrder(read)
	if len(names) == 0 {
		names = slidesByNumber(files)
	}
	if len(names) == 0 {
		return nil, errors.New("docknow: read pptx: no slides found")
	}
	if len(names) > MaxPDFPages {
		names = names[:MaxPDFPages]
	}
	pages := make([]string, len(names))
	blank := true
	for i, name := range names {
		raw, err := read(name)
		if err != nil {
			return nil, err
		}
		text, err := slideText(raw)
		if err != nil {
			return nil, err
		}
		pages[i] = text
		blank = blank && text == ""
	}
	if blank {
		return nil, nil
	}
	return pages, nil
}

// slideOrder reads the slide order from presentation.xml and its
// relationships. It returns nil when either cannot be read.
func slideOrder(read func(string) ([]byte, error)) []string {
	rels, err := read("ppt/_rels/presentation.xml.rels")
	if err != nil {
		return nil
	}
	var parsed struct {
		Items []struct {
			ID     string `xml:"Id,attr"`
			Target string `xml:"Target,attr"`
		} `xml:"Relationship"`
	}
	if xml.Unmarshal(rels, &parsed) != nil {
		return nil
	}
	targets := map[string]string{}
	for _, r := range parsed.Items {
		if strings.HasPrefix(r.Target, "/") {
			targets[r.ID] = strings.TrimPrefix(r.Target, "/")
		} else {
			targets[r.ID] = path.Join("ppt", r.Target)
		}
	}
	pres, err := read("ppt/presentation.xml")
	if err != nil {
		return nil
	}
	var out []string
	d := xml.NewDecoder(bytes.NewReader(pres))
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			return nil
		}
		el, ok := tok.(xml.StartElement)
		if !ok || el.Name.Local != "sldId" {
			continue
		}
		for _, a := range el.Attr {
			// r:id, not the plain numeric id
			if a.Name.Local == "id" && a.Name.Space != "" {
				if t, ok := targets[a.Value]; ok {
					out = append(out, t)
				}
			}
		}
	}
}

func slidesByNumber(files map[string]*zip.File) []string {
	num := map[string]int{}
	var out []string
	for name := range files {
		if m := pptxSlideName.FindStringSubmatch(name); m != nil {
			num[name], _ = strconv.Atoi(m[1])
			out = append(out, name)
		}
	}
	sort.Slice(out, func(i, j int) bool { return num[out[i]] < num[out[j]] })
	return out
}

// slideText collects the DrawingML text runs of one slide, one paragraph per
// line.
func slideText(raw []byte) (string, error) {
	d := xml.NewDecoder(bytes.NewReader(raw))
	var sb strings.Builder
	inText := false
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", fmt.Errorf("docknow: read pptx slide: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if strings.Contains(t.Name.Space, "drawingml") {
				switch t.Name.Local {
				case "t":
					inText = true
				case "br":
					sb.WriteByte('\n')
				}
			}
		case xml.EndElement:
			if strings.Contains(t.Name.Space, "drawingml") {
				switch t.Name.Local {
				case "t":
					inText = false
				case "p":
					sb.WriteByte('\n')
				}
			}
		case xml.CharData:
			if inText {
				sb.Write(t)
			}
		}
	}
	var lines []string
	for _, l := range strings.Split(cleanText(sb.String()), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	text := strings.Join(lines, "\n")
	if r := []rune(text); len(r) > pptxMaxSlideRunes {
		text = string(r[:pptxMaxSlideRunes])
	}
	return text, nil
}
