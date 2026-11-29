package agents

import (
	"encoding/json"
	"fmt"
	"net/url"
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
		out = append(out, ev)
	}
	if blk.Type == "web_fetch_tool_result" && len(out) == 1 {
		return out, false, out[0].URL, nil
	}
	return out, false, fmt.Sprintf("%d results", len(out)), nil
}
