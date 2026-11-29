package agents

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"backend/modules/proposals"

	"github.com/anthropics/anthropic-sdk-go/v2"
)

// rWebBlock is the part of a web_search_tool_result or web_fetch_tool_result
// block the runner reads.
type rWebBlock struct {
	Type      string          `json:"type"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
}

type rWebItem struct {
	Type        string `json:"type"`
	URL         string `json:"url"`
	Title       string `json:"title"`
	PageAge     string `json:"page_age"`
	RetrievedAt string `json:"retrieved_at"`
	ErrorCode   string `json:"error_code"`
	Content     struct {
		Title string `json:"title"`
	} `json:"content"`
}

// addServerSteps stores one SERVER_TOOL step per web search or fetch result in
// the response, with the URLs found as WEB evidence. The Response column keeps
// the raw result block, so fetched text can be read back for quote checks.
func (r *rRun) addServerSteps(m *anthropic.BetaMessage) error {
	inputs := map[string]string{}
	for _, b := range m.Content {
		if b.Type == "server_tool_use" {
			in := string(b.Input)
			if in == "" {
				in = "{}"
			}
			inputs[b.ID] = in
		}
	}
	for _, b := range m.Content {
		if b.Type != "web_search_tool_result" && b.Type != "web_fetch_tool_result" {
			continue
		}
		raw := b.RawJSON()
		if raw == "" {
			continue
		}
		sources, isErr, summary, err := rParseWeb(raw, r.now())
		if err != nil {
			return err
		}
		name := "web_search"
		if b.Type == "web_fetch_tool_result" {
			name = "web_fetch"
		}
		r.traceServerTool(name, b.ToolUseID, isErr)
		if _, err := r.addStep(rKindServerTool, name, inputs[b.ToolUseID], raw, sources, name+": "+summary, isErr, 0); err != nil {
			return err
		}
	}
	return nil
}

// rPageDate reads a search result's page_age, either a date or an age such as
// "3 days ago". It returns nil for anything it does not understand, so a source
// is never given a date it did not state.
func rPageDate(age string, now time.Time) *time.Time {
	age = strings.TrimSpace(age)
	if age == "" {
		return nil
	}
	for _, layout := range []string{"January 2, 2006", "Jan 2, 2006", "2 January 2006", "2006-01-02", time.RFC3339} {
		if t, err := time.Parse(layout, age); err == nil {
			return &t
		}
	}
	m := rRelativeAge.FindStringSubmatch(strings.ToLower(age))
	if m == nil {
		return nil
	}
	n, err := strconv.Atoi(m[1])
	if err != nil || n > 1000 {
		return nil
	}
	var t time.Time
	switch m[2] {
	case "minute":
		t = now.Add(-time.Duration(n) * time.Minute)
	case "hour":
		t = now.Add(-time.Duration(n) * time.Hour)
	case "day":
		t = now.AddDate(0, 0, -n)
	case "week":
		t = now.AddDate(0, 0, -7*n)
	case "month":
		t = now.AddDate(0, -n, 0)
	default:
		t = now.AddDate(-n, 0, 0)
	}
	return &t
}

var rRelativeAge = regexp.MustCompile(`^(\d+)\s+(minute|hour|day|week|month|year)s?\s+ago$`)

// rParseWeb reads the sources out of a raw web result block.
func rParseWeb(raw string, now time.Time) ([]proposals.Evidence, bool, string, error) {
	var blk rWebBlock
	if err := json.Unmarshal([]byte(raw), &blk); err != nil {
		return nil, false, "", fmt.Errorf("agents: web result: %w", err)
	}
	var items []rWebItem
	if len(blk.Content) > 0 && blk.Content[0] == '[' {
		if err := json.Unmarshal(blk.Content, &items); err != nil {
			return nil, false, "", fmt.Errorf("agents: web result: %w", err)
		}
	} else if len(blk.Content) > 0 {
		var one rWebItem
		if err := json.Unmarshal(blk.Content, &one); err != nil {
			return nil, false, "", fmt.Errorf("agents: web result: %w", err)
		}
		items = []rWebItem{one}
	}
	var out []proposals.Evidence
	for _, it := range items {
		if it.ErrorCode != "" {
			return nil, true, "error " + it.ErrorCode, nil
		}
		if it.URL == "" {
			continue
		}
		ev := proposals.Evidence{Kind: proposals.EvidenceWeb, URL: it.URL, Title: it.Title}
		if ev.Title == "" {
			ev.Title = it.Content.Title
		}
		if u, err := url.Parse(it.URL); err == nil {
			ev.Publisher = u.Hostname()
		}
		at := now
		if it.RetrievedAt != "" {
			if t, err := time.Parse(time.RFC3339, it.RetrievedAt); err == nil {
				at = t
			}
		}
		ev.RetrievedAt = &at
		ev.PublishedAt = rPageDate(it.PageAge, now)
		out = append(out, ev)
	}
	if blk.Type == "web_fetch_tool_result" && len(out) == 1 {
		return out, false, out[0].URL, nil
	}
	return out, false, fmt.Sprintf("%d results", len(out)), nil
}
