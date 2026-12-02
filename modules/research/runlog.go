package research

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

	"backend/models"
	"backend/modules/agents"
	"backend/modules/agents/tools"
	"backend/modules/profiles"
	"backend/modules/proposals"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Run is one section run as the API shows it (GET /runs/:id).
type Run struct {
	ID            uuid.UUID  `json:"id"`
	Status        string     `json:"status"`
	StopReason    string     `json:"stop_reason"`
	Message       string     `json:"message"`
	Reason        string     `json:"reason"`
	Focus         string     `json:"focus"`
	Trigger       string     `json:"trigger"`
	StartedBy     uuid.UUID  `json:"started_by"`
	StartedByName string     `json:"started_by_name"`
	CreatedAt     time.Time  `json:"created_at"`
	StartedAt     *time.Time `json:"started_at"`
	FinishedAt    *time.Time `json:"finished_at"`
	CostMicroUSD  int64      `json:"cost_micro_usd"`
	Searches      int64      `json:"searches"`
	Fetches       int64      `json:"fetches"`
	ProposalCount int64      `json:"proposal_count"`
	CanCancel     bool       `json:"can_cancel"`
}

// runMessage is the plain-English outcome of a finished run.
func runMessage(status, stop string) string {
	switch agents.RunStatus(status) {
	case agents.RunSucceeded:
		return "This part of the research finished."
	case agents.RunCancelled:
		return "This part of the research was cancelled."
	case agents.RunReduced, agents.RunFailed:
		return sectionMessage(agents.RunStatus(status), stop)
	}
	return ""
}

// runViews converts runs for the viewer. Suggestion counts leave out types
// the viewer may not see. Runs are cancelled through their report, so
// can_cancel is always false here.
func (s *Service) runViews(db *gorm.DB, v *viewer, runs []models.AgentRun) ([]Run, error) {
	out := make([]Run, 0, len(runs))
	if len(runs) == 0 {
		return out, nil
	}
	ids := make([]uuid.UUID, 0, len(runs))
	users := []uuid.UUID{}
	for _, r := range runs {
		ids = append(ids, r.ID)
		users = append(users, r.StartedBy)
	}
	type countRow struct {
		RunID uuid.UUID
		N     int64
	}
	var counts []countRow
	q := clean(db).Model(&models.Proposal{}).Select("run_id, COUNT(*) AS n").
		Where("tenant_id = ? AND run_id IN ? AND feature = ?", v.actor.TenantID, ids, Feature)
	if !v.pep {
		q = q.Where("type <> ?", TypePEP)
	}
	if !v.sensitive {
		q = q.Where("type NOT IN ?", []string{TypeNote, TypeContact})
	}
	if err := q.Group("run_id").Scan(&counts).Error; err != nil {
		return nil, err
	}
	byRun := map[uuid.UUID]int64{}
	for _, c := range counts {
		byRun[c.RunID] = c.N
	}
	names, err := userNames(db, v.actor.TenantID, users)
	if err != nil {
		return nil, err
	}
	for _, r := range runs {
		in, _ := readInput(r.Input)
		var sp agents.Spent
		_ = json.Unmarshal([]byte(r.Spent), &sp)
		trigger := in.Trigger
		if trigger == "" {
			trigger = TriggerManual
		}
		out = append(out, Run{
			ID: r.ID, Status: r.Status, StopReason: r.StopReason, Message: runMessage(r.Status, r.StopReason),
			Reason: r.Reason, Focus: in.Focus, Trigger: trigger, StartedBy: r.StartedBy, StartedByName: names[r.StartedBy],
			CreatedAt: r.CreatedAt, StartedAt: r.StartedAt, FinishedAt: r.FinishedAt, CostMicroUSD: r.CostMicro,
			Searches: sp.Searches, Fetches: sp.Fetches, ProposalCount: byRun[r.ID],
		})
	}
	return out, nil
}

// GetRun returns one section run with its log, as the viewer may see it.
func (s *Service) GetRun(db *gorm.DB, actor profiles.Actor, runID uuid.UUID) (*Run, []Step, error) {
	if !actorOK(actor) {
		return nil, nil, ErrNotFound
	}
	run, err := loadRun(db, actor.TenantID, runID)
	if err != nil {
		return nil, nil, err
	}
	v := s.newViewer(db, actor)
	views, err := s.runViews(db, v, []models.AgentRun{*run})
	if err != nil {
		return nil, nil, err
	}
	steps, err := s.steps(db, v, run)
	if err != nil {
		return nil, nil, err
	}
	return &views[0], steps, nil
}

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
	case ToolContact:
		// the step never shows the email address or phone number
		st.Kind, st.Title = StepProposal, "Suggested contact details"
		st.Detail = proposeDetail(r)
	case ToolFinding:
		// the step kinds of the run log are unchanged, so a finding is a NOTE
		st.Kind, st.Title = StepNote, "Recorded a finding"
		st.Sources = sourcesFor(r.Sources, v)
		st.Detail = findingDetail(r)
	case ToolBrief:
		st.Kind, st.Title = StepNote, "Wrote the summary for you"
		if r.IsError {
			st.Detail = "Not saved: the summary did not pass the checks."
		}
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

// findingDetail reads the outcome report_finding wrote in its summary.
func findingDetail(r models.AgentStep) string {
	switch {
	case strings.Contains(r.Summary, ": recorded"):
		return "Added to the report."
	case strings.Contains(r.Summary, ": already recorded"):
		return "Already in the report."
	case r.IsError:
		return "Not recorded: the finding did not pass the checks."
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
