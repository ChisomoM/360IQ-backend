package research

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

	"backend/models"
	"backend/modules/agents/tools"
	"backend/modules/proposals"

	"gorm.io/gorm"
)

// Step kinds in the run log.
const (
	StepSearch   = "SEARCH"
	StepFetch    = "FETCH"
	StepRecord   = "RECORD"
	StepDocument = "DOCUMENT"
	StepProposal = "PROPOSAL"
	StepNote     = "NOTE"
)

// Source is one source of a step as the run log shows it.
type Source struct {
	Kind        string     `json:"kind"`
	URL         string     `json:"url"`
	Title       string     `json:"title"`
	Publisher   string     `json:"publisher"`
	DocumentID  string     `json:"document_id"`
	Page        int        `json:"page"`
	PublishedAt *time.Time `json:"published_at"`
	RetrievedAt *time.Time `json:"retrieved_at"`
}

// Step is one line of the run log. Titles and details are built by code from
// the stored steps. Model output and raw tool input or output are never
// returned.
type Step struct {
	Seq     int       `json:"seq"`
	Kind    string    `json:"kind"`
	Title   string    `json:"title"`
	Detail  string    `json:"detail"`
	IsError bool      `json:"is_error"`
	Hidden  bool      `json:"hidden"`
	At      time.Time `json:"at"`
	Sources []Source  `json:"sources"`
}

// Stored step kinds and names (see modules/agents/runner.go).
const (
	storedModel      = "MODEL"
	storedTool       = "TOOL"
	storedServerTool = "SERVER_TOOL"
	storedNote       = "NOTE"
	notePrompt       = "prompt"
)

// maxLogSteps bounds the steps read for one run log.
const maxLogSteps = 1000

// hiddenTitle is shown in place of a step the viewer may not see.
const hiddenTitle = "This step is not shown to you."

var fieldLabels = map[string]string{
	"legal_name": "Legal name", "registration_number": "Registration number", "website": "Website",
	"industry": "Industry", "size_band": "Company size", "address": "Address", "district": "District",
	"province": "Province", "country": "Country", "background_notes": "Background notes", "reputation_notes": "Reputation notes",
}

var signalLabels = map[string]string{
	"COMPANY_DETAIL": "Company detail", "NEED": "Need", "BUDGET": "Budget", "TIMELINE": "Timeline",
	"CONNECTION": "Connection", "NOTE": "Note",
}

// toolMeta is the part of a stored TOOL step's request the log reads.
type toolMeta struct {
	Input json.RawMessage `json:"input"`
}

// steps builds the run log for the viewer.
//
// Privacy rules:
//   - A viewer without research.pep sees no trace of a PEP check: those steps
//     are hidden. In a run where the PEP tool was called, the PEP person's name
//     may also be in search queries and fetched page addresses, so for such a
//     viewer every web search and fetch step of that run is hidden as well.
//   - Model turns are left out entirely: they hold the model's own text.
//   - A document source is shown only to a viewer who may open the document.
func (s *Service) steps(db *gorm.DB, v *viewer, run *models.AgentRun) ([]Step, error) {
	var rows []models.AgentStep
	if err := clean(db).Select("id", "seq", "kind", "name", "request", "sources", "summary", "is_error", "at").
		Where("tenant_id = ? AND run_id = ?", v.actor.TenantID, run.ID).
		Order("seq ASC").Limit(maxLogSteps).Find(&rows).Error; err != nil {
		return nil, err
	}
	pepRun := false
	for _, r := range rows {
		if r.Kind == storedTool && r.Name == ToolPEP {
			pepRun = true
		}
	}
	hideWeb := pepRun && !v.pep

	out := []Step{}
	for _, r := range rows {
		st := Step{Seq: r.Seq, At: r.At, IsError: r.IsError, Sources: []Source{}}
		switch r.Kind {
		case storedModel:
			continue
		case storedNote:
			if r.Name != notePrompt {
				continue
			}
			st.Kind, st.Title = StepNote, "Research started"
			st.IsError = false
		case storedServerTool:
			s.webStep(&st, r, hideWeb, v)
		case storedTool:
			s.toolStep(&st, r, v)
		default:
			continue
		}
		out = append(out, st)
	}
	return out, nil
}

// webStep fills a web search or fetch step.
func (s *Service) webStep(st *Step, r models.AgentStep, hide bool, v *viewer) {
	if r.Name == "web_fetch" {
		st.Kind, st.Title = StepFetch, "Read a web page"
	} else {
		st.Kind, st.Title = StepSearch, "Searched the web"
	}
	if hide {
		st.Hidden, st.IsError = true, false
		return
	}
	var in struct {
		Query string `json:"query"`
		URL   string `json:"url"`
	}
	_ = json.Unmarshal([]byte(r.Request), &in)
	st.Sources = sourcesFor(r.Sources, v)
	switch st.Kind {
	case StepSearch:
		if q := clipRunes(oneLine(in.Query), 150); q != "" {
			st.Title = fmt.Sprintf("Searched the web for %q", q)
		}
		switch {
		case r.IsError:
			st.Detail = "The search did not work."
		default:
			st.Detail = countDetail(len(st.Sources), "result", "results")
		}
	case StepFetch:
		host := ""
		if len(st.Sources) > 0 {
			host = st.Sources[0].Publisher
		}
		if host == "" {
			if u, err := url.Parse(strings.TrimSpace(in.URL)); err == nil {
				host = u.Hostname()
			}
		}
		if host != "" {
			st.Title = "Read a page on " + host
		}
		if r.IsError {
			st.Detail = "The page could not be read."
		}
	}
}

// toolStep fills a client tool step.
func (s *Service) toolStep(st *Step, r models.AgentStep, v *viewer) {
	var meta toolMeta
	_ = json.Unmarshal([]byte(r.Request), &meta)
	switch r.Name {
	case tools.NameGetCompany:
		st.Kind, st.Title = StepRecord, "Read the company record"
	case tools.NameListPeople:
		st.Kind, st.Title = StepRecord, "Read the people in your records"
	case tools.NameMatchPerson:
		st.Kind, st.Title = StepRecord, "Checked your records for a matching person"
	case tools.NameMatchCompany:
		st.Kind, st.Title = StepRecord, "Checked your records for a matching company"
	case tools.NameSearchDocuments:
		st.Kind, st.Title = StepDocument, "Searched your documents"
		st.Sources = sourcesFor(r.Sources, v)
		if !r.IsError {
			st.Detail = countDetail(len(st.Sources), "match you may open", "matches you may open")
		}
	case tools.NameReadPages:
		st.Kind, st.Title = StepDocument, "Read a document"
		st.Sources = sourcesFor(r.Sources, v)
		if len(st.Sources) > 0 {
			first, last := st.Sources[0].Page, st.Sources[len(st.Sources)-1].Page
			if first == last {
				st.Title = fmt.Sprintf("Read page %d of a document", first)
			} else {
				st.Title = fmt.Sprintf("Read pages %d to %d of a document", first, last)
			}
		}
	case ToolField, ToolNote:
		st.Kind, st.Title = StepProposal, "Suggested a company detail"
		var in struct {
			Content FieldContent `json:"content"`
		}
		_ = json.Unmarshal(meta.Input, &in)
		if l, ok := fieldLabels[in.Content.Field]; ok {
			st.Title = "Suggested a value for " + l
		}
		st.Detail = proposeDetail(r)
	case ToolPerson:
		st.Kind, st.Title = StepProposal, "Suggested a person"
		st.Detail = proposeDetail(r)
	case ToolSignal:
		st.Kind, st.Title = StepProposal, "Suggested a signal"
		var in struct {
			Content SignalContent `json:"content"`
		}
		_ = json.Unmarshal(meta.Input, &in)
		if l, ok := signalLabels[in.Content.SignalType]; ok {
			st.Title = "Suggested a signal: " + l
		}
		st.Detail = proposeDetail(r)
	case ToolPEP:
		if !v.pep {
			st.Kind, st.Title, st.Hidden, st.IsError = StepNote, hiddenTitle, true, false
			return
		}
		st.Kind, st.Title = StepProposal, "Suggested a possible politically exposed person match"
		st.Detail = proposeDetail(r)
	default:
		st.Kind, st.Title = StepNote, "Used a tool"
	}
	if r.IsError && st.Detail == "" {
		st.Detail = "This step did not work."
	}
}

// proposeDetail reads the outcome a propose tool wrote in its summary
// ("<tool>: created <id>", "<tool>: merged <id>", ...). The summary is set by
// code, not by the model.
func proposeDetail(r models.AgentStep) string {
	outcome := r.Summary
	if i := strings.Index(outcome, ": "); i >= 0 {
		outcome = outcome[i+2:]
	}
	switch {
	case strings.HasPrefix(outcome, "created"):
		return "Waiting for review."
	case strings.HasPrefix(outcome, "merged"):
		return "Added evidence to a suggestion that is already waiting for review."
	case strings.HasPrefix(outcome, "already approved"):
		return "This was approved before. Nothing new was stored."
	case strings.HasPrefix(outcome, "permission denied"):
		return "Not allowed in this run."
	case r.IsError:
		return "Not stored: the suggestion did not pass the checks."
	}
	return ""
}

// sourcesFor converts stored step sources for the viewer. Web sources are
// shown; document sources only when the viewer may open the document.
func sourcesFor(raw string, v *viewer) []Source {
	out := []Source{}
	var ev []proposals.Evidence
	if err := json.Unmarshal([]byte(raw), &ev); err != nil {
		return out
	}
	seen := map[string]bool{}
	for _, e := range ev {
		var src Source
		switch e.Kind {
		case proposals.EvidenceWeb:
			if strings.TrimSpace(e.URL) == "" {
				continue
			}
			src = Source{Kind: e.Kind, URL: e.URL, Title: clipRunes(e.Title, 300), Publisher: e.Publisher, PublishedAt: e.PublishedAt, RetrievedAt: e.RetrievedAt}
		case proposals.EvidenceDocument:
			if e.DocumentID == nil {
				continue
			}
			d := v.doc(*e.DocumentID)
			if !d.ok {
				continue
			}
			title := e.Title
			if title == "" {
				title = d.title
			}
			src = Source{Kind: e.Kind, Title: clipRunes(title, 300), DocumentID: e.DocumentID.String(), Page: e.Page, RetrievedAt: e.RetrievedAt}
		default:
			continue
		}
		k := fmt.Sprintf("%s|%s|%s|%d", src.Kind, src.URL, src.DocumentID, src.Page)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, src)
	}
	return out
}

func countDetail(n int, one, many string) string {
	switch n {
	case 0:
		return "No " + many + "."
	case 1:
		return "1 " + one + "."
	}
	return fmt.Sprintf("%d %s.", n, many)
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
