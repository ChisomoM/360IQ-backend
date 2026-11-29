package proposals

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"backend/models"

	"gorm.io/gorm"
)

// SourcesByKind sends each piece of evidence to the SourceText registered for
// its kind. A kind with no registered source is reported as unavailable, so
// the quote is kept with a warning. Example wiring:
//
//	proposals.SourcesByKind{
//		proposals.EvidenceWeb:      proposals.StepSource{},
//		proposals.EvidenceDocument: docknowService,
//	}
type SourcesByKind map[string]SourceText

// Text implements SourceText.
func (m SourcesByKind) Text(ctx context.Context, db *gorm.DB, tenantID string, ev Evidence) (string, bool, error) {
	src, ok := m[ev.Kind]
	if !ok || src == nil {
		return "", false, nil
	}
	return src.Text(ctx, db, tenantID, ev)
}

// StepSource implements SourceText for WEB evidence. It reads the agent step
// named by Evidence.StepID (in the same tenant) and returns the text of the
// cited page only.
//
// When the response names pages (objects with a "url"), only the readable text
// of the object whose url matches Evidence.URL counts. The text is reported as
// unavailable when the step does not hold that page, or holds no readable text
// for it (a web search result carries only an encrypted body). A response that
// names no pages is used as a whole: every string value of the JSON, one per
// line, or the raw response when it is not JSON.
//
// Other kinds, evidence without a step, a missing step or an empty response are
// also reported as unavailable.
type StepSource struct{}

// Text implements SourceText.
func (StepSource) Text(ctx context.Context, db *gorm.DB, tenantID string, ev Evidence) (string, bool, error) {
	if ev.Kind != EvidenceWeb || ev.StepID == nil {
		return "", false, nil
	}
	var step models.AgentStep
	err := clean(db).WithContext(ctx).Where("tenant_id = ? AND id = ?", tenantID, *ev.StepID).First(&step).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	text := stepText(step.Response, ev.URL)
	if strings.TrimSpace(text) == "" {
		return "", false, nil
	}
	return text, true, nil
}

// stepText turns a stored step response into the searchable text of one page.
func stepText(response, pageURL string) string {
	if strings.TrimSpace(response) == "" {
		return ""
	}
	var v interface{}
	if err := json.Unmarshal([]byte(response), &v); err != nil {
		return response
	}
	pages := findPages(v, nil)
	if len(pages) == 0 {
		return strings.Join(allStrings(v, nil), "\n")
	}
	want := normalURL(pageURL)
	var parts []string
	for _, p := range pages {
		if u, _ := p["url"].(string); want != "" && normalURL(u) == want {
			parts = pageText(p, parts)
		}
	}
	return strings.Join(parts, "\n")
}

// findPages collects the outermost objects that have a non-empty "url".
func findPages(x interface{}, out []map[string]interface{}) []map[string]interface{} {
	switch t := x.(type) {
	case []interface{}:
		for _, e := range t {
			out = findPages(e, out)
		}
	case map[string]interface{}:
		if u, _ := t["url"].(string); u != "" {
			return append(out, t)
		}
		for _, e := range t {
			out = findPages(e, out)
		}
	}
	return out
}

// pageText collects the readable body of a page object: "text" and "snippet"
// strings and the "data" of plain-text sources, at any depth. Titles are added
// only when there is a body, so a page with nothing but a title counts as
// unreadable. Encrypted and binary content is never included.
func pageText(page map[string]interface{}, out []string) []string {
	var body, titles []string
	var walk func(interface{})
	walk = func(x interface{}) {
		switch t := x.(type) {
		case []interface{}:
			for _, e := range t {
				walk(e)
			}
		case map[string]interface{}:
			for k, e := range t {
				s, isString := e.(string)
				switch {
				case !isString:
					walk(e)
				case k == "text" || k == "snippet" || k == "content":
					body = append(body, s)
				case k == "data" && t["type"] == "text":
					body = append(body, s)
				case k == "title":
					titles = append(titles, s)
				}
			}
		}
	}
	walk(page)
	if len(body) == 0 {
		return out
	}
	return append(append(out, titles...), body...)
}

func allStrings(x interface{}, out []string) []string {
	switch t := x.(type) {
	case string:
		out = append(out, t)
	case []interface{}:
		for _, e := range t {
			out = allStrings(e, out)
		}
	case map[string]interface{}:
		for _, e := range t {
			out = allStrings(e, out)
		}
	}
	return out
}

// normalURL makes two spellings of one address compare equal: scheme and host
// case, a trailing slash and the fragment do not matter.
func normalURL(raw string) string {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	u.Scheme, u.Host = strings.ToLower(u.Scheme), strings.ToLower(u.Host)
	u.Fragment, u.RawFragment = "", ""
	u.Path, u.RawPath = strings.TrimRight(u.Path, "/"), ""
	return u.String()
}
