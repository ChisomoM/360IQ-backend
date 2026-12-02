package research

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"backend/models"
	"backend/modules/agents"
	"backend/modules/agents/tools"
	"backend/modules/profiles"
	"backend/modules/proposals"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Finding tones.
const (
	TonePositive = "POSITIVE"
	ToneNegative = "NEGATIVE"
	ToneNeutral  = "NEUTRAL"
)

var tones = []string{TonePositive, ToneNegative, ToneNeutral}

// Limits of the report tools.
const (
	maxFindingTitleRunes  = 200
	maxFindingDetailRunes = 2000
	maxFindingEvidence    = 10
	maxFindingsPerRun     = 40
	maxBriefTextRunes     = 2000
	maxNextSteps          = 5
	maxNextStepRunes      = 300
)

// rePublicOffice catches public office and political facts about people,
// which only propose_pep_match may record. It is a backstop next to the
// prompt, like the protected attribute filter: "Ministry" passes, "minister"
// does not.
var rePublicOffice = regexp.MustCompile(`(?i)\bpolitically[\s-]+exposed\b|\bpeps?\b|\bpublic[\s-]+office\b|\bmember[\s-]+of[\s-]+parliament\b|\bparliamentarian\b|\bminister\b|\bsenator\b|\bpolitical[\s-]+part(y|ies)\b`)

func publicOffice(texts ...string) bool {
	for _, t := range texts {
		if rePublicOffice.MatchString(t) {
			return true
		}
	}
	return false
}

// toolError is a result the model can act on.
func toolError(name, msg, summary string) agents.ToolResult {
	return agents.ToolResult{Content: msg, IsError: true, Summary: name + ": " + summary}
}

// decodeTool reads a tool input strictly: unknown fields and trailing data
// are errors.
func decodeTool(input json.RawMessage, v any) error {
	if len(bytes.TrimSpace(input)) == 0 {
		input = json.RawMessage("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(input))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("the input does not match the tool schema: %v", err)
	}
	if dec.More() {
		return errors.New("the input has extra data")
	}
	return nil
}

// toolRun loads the run a report tool is called in and its input.
func toolRun(ctx context.Context, tc agents.ToolContext) (models.AgentRun, runInput, bool, error) {
	var run models.AgentRun
	if tc.RunID == uuid.Nil || tc.DB == nil {
		return run, runInput{}, false, nil
	}
	err := clean(tc.DB).WithContext(ctx).Select("id", "agent", "input", "subject_id").Where("tenant_id = ? AND id = ?", tc.Actor.TenantID, tc.RunID).Take(&run).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return run, runInput{}, false, nil
	}
	if err != nil {
		return run, runInput{}, false, err
	}
	in, ok := readInput(run.Input)
	return run, in, ok, nil
}

func toolActorOK(tc agents.ToolContext) error {
	if !actorOK(tc.Actor) || tc.DB == nil {
		return errors.New("research: the run has no starting user")
	}
	return nil
}

// ---- report_finding ----

type findingTool struct{ svc *Service }

func newFindingTool(svc *Service) agents.Tool { return findingTool{svc: svc} }

func (findingTool) Name() string { return ToolFinding }

func (findingTool) Description() string {
	return "Record one fact about the company in the research report, with its sources. It adds to the report the user reads and changes no records. " +
		"Quotes are checked against the stored text of the source, and a quote that is not there rejects the finding. A finding backed only by " +
		"search results (no page text) is stored as not checked. Never record race, ethnicity, tribe, religion, gender, age, health, political " +
		"opinions or public office facts about people."
}

func (findingTool) InputSchema() map[string]any {
	return sObject(map[string]any{
		"title":       sString("A short title, for example: Won a 2.4 million dollar road contract."),
		"detail":      sString("One to four plain sentences with the real names, numbers and dates the source gives."),
		"occurred_on": sString("Date of the event, YYYY-MM-DD, when the source gives it; otherwise empty string."),
		"tone":        sEnum("POSITIVE when good for the company, NEGATIVE when bad for it, otherwise NEUTRAL.", tones),
		"evidence":    sArray("Sources backing the fact, strongest first, at most 10.", tools.EvidenceSchema(proposals.EvidenceWeb, proposals.EvidenceDocument)),
	})
}

func (findingTool) Class() agents.ToolClass { return agents.ToolPropose }
func (findingTool) Permission() string      { return "" }
func (findingTool) PersonalData() bool      { return true }

type findingIn struct {
	Title      *string                `json:"title"`
	Detail     *string                `json:"detail"`
	OccurredOn *string                `json:"occurred_on"`
	Tone       *string                `json:"tone"`
	Evidence   *[]tools.EvidenceInput `json:"evidence"`
}

// validate checks every field. A missing field is an error: the tool is not
// sent as strict, so nothing else guarantees it is there.
func (in findingIn) validate() (title, detail string, on *time.Time, tone, msg string) {
	switch {
	case in.Title == nil:
		return "", "", nil, "", "title is required."
	case in.Detail == nil:
		return "", "", nil, "", "detail is required."
	case in.OccurredOn == nil:
		return "", "", nil, "", "occurred_on is required: a date YYYY-MM-DD or an empty string."
	case in.Tone == nil:
		return "", "", nil, "", "tone is required: POSITIVE, NEGATIVE or NEUTRAL."
	case in.Evidence == nil:
		return "", "", nil, "", "evidence is required."
	}
	if err := checkText("title", *in.Title, maxFindingTitleRunes, true); err != nil {
		return "", "", nil, "", err.Error() + "."
	}
	if err := checkText("detail", *in.Detail, maxFindingDetailRunes, true); err != nil {
		return "", "", nil, "", err.Error() + "."
	}
	d, err := parseDay("occurred_on", *in.OccurredOn)
	if err != nil {
		return "", "", nil, "", err.Error() + "."
	}
	if !oneOf(*in.Tone, tones) {
		return "", "", nil, "", "tone must be POSITIVE, NEGATIVE or NEUTRAL."
	}
	if n := len(*in.Evidence); n == 0 || n > maxFindingEvidence {
		return "", "", nil, "", fmt.Sprintf("Give from 1 to %d pieces of evidence.", maxFindingEvidence)
	}
	title, detail = strings.TrimSpace(*in.Title), strings.TrimSpace(*in.Detail)
	if hits := proposals.ProtectedAttributes(title, detail); len(hits) > 0 {
		return "", "", nil, "", "The finding refers to a protected attribute (" + strings.Join(hits, ", ") + "). Leave that out, or drop the finding."
	}
	if publicOffice(title, detail) {
		return "", "", nil, "", "Findings never hold public office or political facts about people. Describe what a public body did (for example the Ministry of Mines) without naming office holders, or drop the finding."
	}
	return title, detail, d, *in.Tone, ""
}

// titleKey normalises a title, to refuse the same finding twice in a report.
func titleKey(title string) string {
	return strings.Join(strings.Fields(strings.ToLower(title)), " ")
}

func (t findingTool) Call(ctx context.Context, tc agents.ToolContext, input json.RawMessage) (agents.ToolResult, error) {
	if err := toolActorOK(tc); err != nil {
		return agents.ToolResult{}, err
	}
	var in findingIn
	if err := decodeTool(input, &in); err != nil {
		return toolError(ToolFinding, err.Error(), "invalid input"), nil
	}
	run, ri, ok, err := toolRun(ctx, tc)
	if err != nil {
		return agents.ToolResult{}, err
	}
	sp, isSection := specByKey(ri.Section)
	if !ok || !isSection || !sp.web || run.Agent != sp.agent {
		return toolError(ToolFinding, "This run is not part of a research report. Do not call this tool again in this run.", "no report"), nil
	}
	title, detail, on, tone, msg := in.validate()
	if msg != "" {
		return toolError(ToolFinding, msg+" Fix it and call again.", "rejected"), nil
	}
	db := clean(tc.DB).WithContext(ctx)
	tenant := tc.Actor.TenantID

	var n int64
	if err := db.Model(&models.ResearchFinding{}).Where("tenant_id = ? AND run_id = ?", tenant, run.ID).Count(&n).Error; err != nil {
		return agents.ToolResult{}, err
	}
	if n >= maxFindingsPerRun {
		return toolError(ToolFinding, fmt.Sprintf("This section already has %d findings, the most allowed. Finish with your closing sentences.", maxFindingsPerRun), "too many findings"), nil
	}
	key := titleKey(title)
	if err := db.Model(&models.ResearchFinding{}).Where("tenant_id = ? AND report_id = ? AND title_key = ?", tenant, ri.ReportID, key).Count(&n).Error; err != nil {
		return agents.ToolResult{}, err
	}
	if n > 0 {
		out, _ := json.Marshal(map[string]string{"status": "already_recorded", "note": "A finding with this title is already in the report. Do not record it again."})
		return agents.ToolResult{Content: string(out), Summary: ToolFinding + ": already recorded"}, nil
	}

	evidence, msg, err := tools.CheckEvidence(db, tc, []string{proposals.EvidenceWeb, proposals.EvidenceDocument}, *in.Evidence)
	if err != nil {
		return agents.ToolResult{}, err
	}
	if msg != "" {
		return toolError(ToolFinding, msg+" Fix the evidence and call again.", "bad evidence"), nil
	}
	var sources []proposals.SourceText
	if t.svc.engine != nil && t.svc.engine.Proposals != nil {
		sources = t.svc.engine.Proposals.Sources
	}
	verified, msg, err := tools.CheckQuotes(ctx, db, tenant, sources, evidence)
	if err != nil {
		return agents.ToolResult{}, err
	}
	if msg != "" {
		return toolError(ToolFinding, msg+" Fix the quote and call again, or drop the finding.", "quote not found"), nil
	}
	evJSON, err := json.Marshal(evidence)
	if err != nil {
		return agents.ToolResult{}, err
	}
	f := models.ResearchFinding{
		TenantBaseModel: models.TenantBaseModel{TenantID: tenant}, ReportID: ri.ReportID, RunID: run.ID, CompanyID: ri.CompanyID,
		Section: sp.key, Title: title, Detail: detail, OccurredOn: on, Tone: tone, Verified: verified, Evidence: string(evJSON), TitleKey: key,
	}
	if err := db.Create(&f).Error; err != nil {
		return agents.ToolResult{}, err
	}
	note := "Recorded in the report."
	if !verified {
		note = "Recorded in the report as not checked: no stored page text holds the quote."
	}
	out, _ := json.Marshal(map[string]any{"status": "recorded", "finding_id": f.ID.String(), "verified": verified, "note": note})
	srcs := make([]proposals.Evidence, len(evidence))
	copy(srcs, evidence)
	for i := range srcs {
		srcs[i].Quote = ""
	}
	return agents.ToolResult{Content: string(out), Summary: ToolFinding + ": recorded " + f.ID.String(), Sources: srcs}, nil
}

// ---- save_brief ----

type briefTool struct{ svc *Service }

func newBriefTool(svc *Service) agents.Tool { return briefTool{svc: svc} }

func (briefTool) Name() string { return ToolBrief }

func (briefTool) Description() string {
	return "Save the \"For you\" section of the research report. A second call replaces the first. It changes no records. " +
		"Never write email addresses or phone numbers, protected attributes or public office facts about people."
}

func (briefTool) InputSchema() map[string]any {
	return sObject(map[string]any{
		"overview":    sString("Two to four plain sentences on who the company is and what matters most now."),
		"fit":         sString("Where the company could need what the organisation offers, or why that is unclear."),
		"connections": sString("Links between the company and the organisation, or empty string when none are known."),
		"opening":     sString("A suggested opening for the next conversation, based on a dated finding, or empty string."),
		"next_steps":  sArray("Up to five short, concrete actions.", sString("One action.")),
		"assumptions": sString("What you assumed and what you could not check."),
	})
}

func (briefTool) Class() agents.ToolClass { return agents.ToolPropose }
func (briefTool) Permission() string      { return "" }
func (briefTool) PersonalData() bool      { return true }

type briefIn struct {
	Overview    *string   `json:"overview"`
	Fit         *string   `json:"fit"`
	Connections *string   `json:"connections"`
	Opening     *string   `json:"opening"`
	NextSteps   *[]string `json:"next_steps"`
	Assumptions *string   `json:"assumptions"`
}

// validate checks every field and returns the cleaned values.
func (in briefIn) validate() (models.ResearchBrief, string) {
	var b models.ResearchBrief
	fields := []struct {
		name     string
		v        *string
		dst      *string
		required bool
	}{
		{"overview", in.Overview, &b.Overview, true}, {"fit", in.Fit, &b.Fit, false}, {"connections", in.Connections, &b.Connections, false},
		{"opening", in.Opening, &b.Opening, false}, {"assumptions", in.Assumptions, &b.Assumptions, true},
	}
	texts := []string{}
	for _, f := range fields {
		if f.v == nil {
			return b, f.name + " is required."
		}
		if err := checkText(f.name, *f.v, maxBriefTextRunes, f.required); err != nil {
			return b, err.Error() + "."
		}
		*f.dst = strings.TrimSpace(*f.v)
		texts = append(texts, *f.dst)
	}
	if in.NextSteps == nil {
		return b, "next_steps is required: a list of up to five actions, or an empty list."
	}
	if len(*in.NextSteps) > maxNextSteps {
		return b, fmt.Sprintf("next_steps may hold at most %d actions.", maxNextSteps)
	}
	steps := []string{}
	for i, s := range *in.NextSteps {
		if err := checkText(fmt.Sprintf("next_steps item %d", i+1), s, maxNextStepRunes, true); err != nil {
			return b, err.Error() + "."
		}
		steps = append(steps, strings.TrimSpace(s))
	}
	texts = append(texts, steps...)
	if hits := proposals.ProtectedAttributes(texts...); len(hits) > 0 {
		return b, "The text refers to a protected attribute (" + strings.Join(hits, ", ") + "). Leave that out."
	}
	if publicOffice(texts...) {
		return b, "The text holds public office or political facts about people. Leave them out."
	}
	for _, t := range texts {
		if profiles.MaskContactDetails(t) != t {
			return b, "The text holds an email address or phone number. Leave contact details out."
		}
	}
	raw, _ := json.Marshal(steps)
	b.NextSteps = string(raw)
	return b, ""
}

func (t briefTool) Call(ctx context.Context, tc agents.ToolContext, input json.RawMessage) (agents.ToolResult, error) {
	if err := toolActorOK(tc); err != nil {
		return agents.ToolResult{}, err
	}
	var in briefIn
	if err := decodeTool(input, &in); err != nil {
		return toolError(ToolBrief, err.Error(), "invalid input"), nil
	}
	run, ri, ok, err := toolRun(ctx, tc)
	if err != nil {
		return agents.ToolResult{}, err
	}
	if !ok || ri.Section != SectionBrief || run.Agent != AgentBrief {
		return toolError(ToolBrief, "This run is not the summary of a research report. Do not call this tool again in this run.", "no report"), nil
	}
	b, msg := in.validate()
	if msg != "" {
		return toolError(ToolBrief, msg+" Fix it and call again.", "rejected"), nil
	}
	b.TenantID, b.ReportID, b.RunID, b.Sensitive = tc.Actor.TenantID, ri.ReportID, run.ID, ri.Sensitive
	err = clean(tc.DB).WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "report_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"run_id", "overview", "fit", "connections", "opening", "next_steps",
			"assumptions", "sensitive", "updated_at"}),
	}).Create(&b).Error
	if err != nil {
		return agents.ToolResult{}, err
	}
	return agents.ToolResult{Content: `{"status":"saved","note":"The summary is saved. Reply with one plain sentence."}`, Summary: ToolBrief + ": saved"}, nil
}
