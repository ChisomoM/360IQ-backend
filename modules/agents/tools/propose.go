package tools

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"backend/models"
	"backend/modules/agents"
	"backend/modules/proposals"
	"backend/services"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// ProposalCreator is the part of proposals.Service a propose tool uses.
type ProposalCreator interface {
	Create(ctx context.Context, db *gorm.DB, tenantID string, in proposals.NewProposal) (*models.Proposal, error)
}

var _ ProposalCreator = (*proposals.Service)(nil)

// FingerprintFunc builds the stable identity of a claim from its content and
// subject. Two proposals with the same fingerprint (and type) are the same
// claim: the second merges its evidence into the first.
type FingerprintFunc func(content json.RawMessage, subjectID *uuid.UUID) (string, error)

// ProposeSpec describes one propose tool. A feature builds one per proposal
// type it produces and registers it; the proposal type's ApprovalHook must be
// registered on the proposals.Service, or every call reports that the type is
// not available.
type ProposeSpec struct {
	Type        string // proposal type, the ApprovalHook's Type()
	Name        string // tool name; default "propose_" + Type with dots replaced
	Description string // what the claim is and when to propose it; the evidence and confidence rules are added
	// ContentSchema is the strict JSON schema of the content object (checked
	// with CheckStrictSchema when the tool is built).
	ContentSchema map[string]any
	// SubjectKind is the kind of record the claim is about ("ACCOUNT",
	// "CONTACT", "DOCUMENT"), or "" for none.
	SubjectKind string
	// SubjectFromRun takes the subject from the run (its SubjectKind must
	// equal SubjectKind), so the model cannot aim a claim at another record.
	// When false and SubjectKind is set, the model gives subject_id.
	SubjectFromRun bool
	// CheckSubject, when set, checks a subject id the model gave (that it
	// exists in the tenant and the user may see it). Its error message goes
	// back to the model.
	CheckSubject func(ctx context.Context, tc agents.ToolContext, id uuid.UUID) error
	// Feature for the proposal; default the run's feature.
	Feature string
	// Permission is an extra permission code the starting user needs to
	// propose this type ("" for none beyond the definition's).
	Permission   string
	PersonalData bool
	// EvidenceKinds the model may cite; default WEB and DOCUMENT.
	EvidenceKinds []string
	// Fingerprint builds the claim identity; default FingerprintContent.
	Fingerprint FingerprintFunc
}

// FingerprintContent is the default fingerprint: a hash of the subject and the
// whole content, with object keys in a fixed order. Use FingerprintFields when
// a claim should keep its identity while details change.
func FingerprintContent(content json.RawMessage, subjectID *uuid.UUID) (string, error) {
	var v any
	if err := json.Unmarshal(content, &v); err != nil {
		return "", err
	}
	canon, err := json.Marshal(v) // maps marshal with sorted keys
	if err != nil {
		return "", err
	}
	return hashParts(subjectKey(subjectID), string(canon)), nil
}

// FingerprintFields builds the fingerprint from the subject and the named top
// level content fields only, compared without case and extra spaces. For
// example FingerprintFields("field") makes "the industry of company X" one
// claim whatever value is proposed for it.
func FingerprintFields(fields ...string) FingerprintFunc {
	return func(content json.RawMessage, subjectID *uuid.UUID) (string, error) {
		var m map[string]any
		if err := json.Unmarshal(content, &m); err != nil {
			return "", err
		}
		parts := []string{subjectKey(subjectID)}
		for _, f := range fields {
			v := m[f]
			s, ok := v.(string)
			if !ok {
				b, _ := json.Marshal(v)
				s = string(b)
			}
			parts = append(parts, f+"="+strings.Join(strings.Fields(strings.ToLower(s)), " "))
		}
		return hashParts(parts...), nil
	}
}

func subjectKey(id *uuid.UUID) string {
	if id == nil {
		return "-"
	}
	return id.String()
}

func hashParts(parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "\x1f")))
	return hex.EncodeToString(h[:])
}

// proposeTool is a PROPOSE tool built from a ProposeSpec.
type proposeTool struct {
	baseTool
	spec    ProposeSpec
	creator ProposalCreator
	kinds   []string
	fp      FingerprintFunc
}

// NewProposeTool builds a propose tool. It fails when the spec is incomplete
// or the content schema would be rejected by strict tool use.
func NewProposeTool(spec ProposeSpec, creator ProposalCreator) (agents.Tool, error) {
	spec.Type = strings.TrimSpace(spec.Type)
	if spec.Type == "" {
		return nil, errors.New("tools: propose tool needs a proposal type")
	}
	if creator == nil {
		return nil, errors.New("tools: propose tool needs a proposal service")
	}
	if spec.Name == "" {
		spec.Name = "propose_" + strings.NewReplacer(".", "_", " ", "_").Replace(spec.Type)
	}
	if err := checkToolName(spec.Name); err != nil {
		return nil, fmt.Errorf("tools: %w", err)
	}
	if spec.ContentSchema == nil {
		return nil, errors.New("tools: propose tool needs a content schema")
	}
	if err := CheckStrictSchema(spec.ContentSchema); err != nil {
		return nil, fmt.Errorf("tools: content schema of %s: %w", spec.Name, err)
	}
	if spec.SubjectFromRun && spec.SubjectKind == "" {
		return nil, errors.New("tools: SubjectFromRun needs a SubjectKind")
	}
	kinds := spec.EvidenceKinds
	if len(kinds) == 0 {
		kinds = []string{proposals.EvidenceWeb, proposals.EvidenceDocument}
	}
	for _, k := range kinds {
		switch k {
		case proposals.EvidenceWeb, proposals.EvidenceDocument, proposals.EvidenceProfile:
		default:
			return nil, fmt.Errorf("tools: unknown evidence kind %q", k)
		}
	}
	fp := spec.Fingerprint
	if fp == nil {
		fp = FingerprintContent
	}

	evidence := EvidenceSchema(kinds...)
	props := map[string]any{
		"summary":           str("One line saying what is claimed, for the reviewer."),
		"content":           spec.ContentSchema,
		"confidence":        number("Your own confidence that the claim is correct, from 0 to 1. It is shown to the reviewer and decides nothing."),
		"confidence_reason": str("One or two sentences on why you are this confident: how many independent sources agree, how recent and direct they are."),
		"evidence":          array("Sources backing the claim, strongest first, at most 50.", evidence),
	}
	if spec.SubjectKind != "" && !spec.SubjectFromRun {
		props["subject_id"] = str("Id of the " + strings.ToLower(spec.SubjectKind) + " record the claim is about.")
	}
	desc := strings.TrimSpace(spec.Description)
	if desc != "" {
		desc += " "
	}
	desc += "This creates a proposal for a person to review; it changes no records. Every claim needs evidence you found in this run, " +
		"with exact quotes. Quotes are checked against the stored source text and a missing quote rejects the proposal. " +
		"Do not base a claim on race, ethnicity, tribe, religion, gender, age, health or political views."

	return &proposeTool{
		baseTool: baseTool{
			name: spec.Name, description: desc, schema: object(props),
			class: agents.ToolPropose, permission: spec.Permission, personalData: spec.PersonalData,
		},
		spec: spec, creator: creator, kinds: kinds, fp: fp,
	}, nil
}

type proposeIn struct {
	SubjectID        string          `json:"subject_id"`
	Summary          string          `json:"summary"`
	Content          json.RawMessage `json:"content"`
	Confidence       *float64        `json:"confidence"` // a pointer so a missing value is not read as 0
	ConfidenceReason string          `json:"confidence_reason"`
	Evidence         []EvidenceInput `json:"evidence"`
}

type proposeOut struct {
	Status     string   `json:"status"` // created | merged | already_approved
	ProposalID string   `json:"proposal_id,omitempty"`
	Warnings   []string `json:"warnings,omitempty"`
	Note       string   `json:"note"`
}

func (t *proposeTool) Call(ctx context.Context, tc agents.ToolContext, input json.RawMessage) (agents.ToolResult, error) {
	if err := actorError(tc); err != nil {
		return agents.ToolResult{}, err
	}
	var in proposeIn
	if err := decode(input, &in); err != nil {
		return inputError(t.name, err), nil
	}
	db := tc.DB.WithContext(ctx)
	run, haveRun, err := loadRun(db, tc)
	if err != nil {
		return agents.ToolResult{}, err
	}

	subjectKind, subjectID, res := t.subject(ctx, tc, run, haveRun, in.SubjectID)
	if res != nil {
		return *res, nil
	}
	if in.Confidence == nil {
		return userError(t.name, "confidence is required: a number from 0 to 1.", "no confidence"), nil
	}
	if len(in.Evidence) == 0 {
		return userError(t.name, "At least one piece of evidence is required.", "no evidence"), nil
	}
	if len(in.Evidence) > proposals.MaxEvidence {
		return userError(t.name, fmt.Sprintf("At most %d pieces of evidence are allowed.", proposals.MaxEvidence), "too much evidence"), nil
	}
	evidence, msg, err := CheckEvidence(db, tc, t.kinds, in.Evidence)
	if err != nil {
		return agents.ToolResult{}, err
	}
	if msg != "" {
		return userError(t.name, msg+" Fix the evidence and call again.", "bad evidence"), nil
	}
	fingerprint, err := t.fp(in.Content, subjectID)
	if err != nil {
		return userError(t.name, "content is not valid JSON.", "bad content"), nil
	}

	feature := t.spec.Feature
	if feature == "" && haveRun {
		feature = run.Feature
	}
	if feature == "" {
		feature = tc.Agent
	}
	np := proposals.NewProposal{
		Type: t.spec.Type, Feature: feature, SubjectKind: subjectKind, SubjectID: subjectID, Fingerprint: fingerprint,
		Summary: in.Summary, Content: in.Content, Confidence: *in.Confidence, ConfidenceReason: in.ConfidenceReason,
		Evidence: evidence, Model: tc.Model,
	}
	if tc.RunID != uuid.Nil {
		rid := tc.RunID
		np.RunID = &rid
	}

	// Ids of open proposals for the same claim, to tell a merge from a new one.
	var open []uuid.UUID
	if err := db.Model(&models.Proposal{}).
		Where("tenant_id = ? AND type = ? AND fingerprint = ? AND status = ?", tc.Actor.TenantID, t.spec.Type, fingerprint, proposals.StatusProposed).
		Pluck("id", &open).Error; err != nil {
		return agents.ToolResult{}, err
	}

	p, err := t.creator.Create(ctx, db, tc.Actor.TenantID, np)
	switch {
	case errors.Is(err, proposals.ErrSuppressed):
		out := proposeOut{Status: "already_approved", Note: "A reviewer already approved this exact claim. Nothing was stored. Do not propose it again."}
		return jsonResult(t.name, out, "already approved")
	case errors.Is(err, proposals.ErrNoHook):
		return userError(t.name, "Proposals of this type cannot be accepted right now. Do not call this tool again in this run.", "type not available"), nil
	case errors.Is(err, proposals.ErrInvalid):
		reason := strings.TrimPrefix(err.Error(), proposals.ErrInvalid.Error()+": ")
		return userError(t.name, "The proposal was not accepted: "+reason+". Fix it and call again, or drop the claim.", "rejected"), nil
	case err != nil:
		return agents.ToolResult{}, err
	}

	out := proposeOut{Status: "created", ProposalID: p.ID.String(), Note: "Stored for a person to review."}
	if slices.Contains(open, p.ID) {
		out.Status = "merged"
		out.Note = "The same claim was already waiting for review; your evidence was added to it. Do not propose it again."
	}
	if strings.TrimSpace(p.Warnings) != "" {
		_ = json.Unmarshal([]byte(p.Warnings), &out.Warnings)
	}
	r, err := jsonResult(t.name, out, out.Status+" "+p.ID.String())
	if err == nil && !r.IsError {
		r.ProposalIDs = []uuid.UUID{p.ID}
	}
	return r, err
}

// subject works out the subject of the claim. A non-nil result is an error
// to hand back to the model.
func (t *proposeTool) subject(ctx context.Context, tc agents.ToolContext, run models.AgentRun, haveRun bool, given string) (string, *uuid.UUID, *agents.ToolResult) {
	kind := t.spec.SubjectKind
	if kind == "" {
		return "", nil, nil
	}
	if t.spec.SubjectFromRun {
		if !haveRun || run.SubjectID == nil || !strings.EqualFold(run.SubjectKind, kind) {
			r := userError(t.name, "This run has no "+strings.ToLower(kind)+" to make claims about. Do not call this tool again in this run.", "no subject")
			return "", nil, &r
		}
		id := *run.SubjectID
		return kind, &id, nil
	}
	id, err := uuid.Parse(strings.TrimSpace(given))
	if err != nil {
		r := userError(t.name, "subject_id is not a valid id.", "bad subject")
		return "", nil, &r
	}
	if t.spec.CheckSubject != nil {
		if err := t.spec.CheckSubject(ctx, tc, id); err != nil {
			r := userError(t.name, "subject_id cannot be used: "+err.Error(), "bad subject")
			return "", nil, &r
		}
	}
	return kind, &id, nil
}

// EvidenceInput is one piece of evidence as a tool receives it (the shape of
// EvidenceSchema).
type EvidenceInput struct {
	Kind       string `json:"kind"`
	URL        string `json:"url"`
	DocumentID string `json:"document_id"`
	Page       int    `json:"page"`
	Field      string `json:"field"`
	Quote      string `json:"quote"`
}

// EvidenceSchema is the schema of one piece of evidence that allows the given
// kinds (WEB, DOCUMENT, PROFILE). Tools that cite sources use it so every
// tool asks for evidence the same way.
func EvidenceSchema(kinds ...string) map[string]any {
	return object(map[string]any{
		"kind":        enum("Where the evidence comes from.", kinds...),
		"url":         str("WEB: the page URL exactly as returned by web_search or web_fetch in this run. Otherwise empty string."),
		"document_id": str("DOCUMENT: the document id. Otherwise empty string."),
		"page":        integer("DOCUMENT: the page number the quote is on. Otherwise 0."),
		"field":       str("PROFILE: the profile field name. Otherwise empty string."),
		"quote":       str("The exact words from the source that support the claim, copied without changes. Empty string only when there is no text to quote."),
	})
}

// CheckEvidence turns a tool's evidence into checked proposals.Evidence. Web
// evidence must name a page a web tool returned in this run (its step is
// attached so the quote can be checked against the stored page). Document
// evidence must name a document the starting user may open. Only the given
// kinds are allowed. msg is a problem to report to the model; err is a
// database failure.
func CheckEvidence(db *gorm.DB, tc agents.ToolContext, kinds []string, items []EvidenceInput) ([]proposals.Evidence, string, error) {
	var web map[string]proposals.Evidence
	docs := map[uuid.UUID]*models.Document{}
	out := make([]proposals.Evidence, 0, len(items))
	for i, it := range items {
		n := i + 1
		if !slices.Contains(kinds, it.Kind) {
			return nil, fmt.Sprintf("Evidence %d: kind %q is not allowed here.", n, it.Kind), nil
		}
		quote := strings.TrimSpace(it.Quote)
		switch it.Kind {
		case proposals.EvidenceWeb:
			if strings.TrimSpace(it.URL) == "" {
				return nil, fmt.Sprintf("Evidence %d: a web source needs its URL.", n), nil
			}
			if web == nil {
				var err error
				if web, err = webSources(db, tc); err != nil {
					return nil, "", err
				}
			}
			found, ok := web[normalURL(it.URL)]
			if !ok {
				return nil, fmt.Sprintf("Evidence %d: %s was not returned by web_search or web_fetch in this run. Cite only pages you found in this run.", n, clipText(it.URL, 200)), nil
			}
			found.Quote = quote
			out = append(out, found)
		case proposals.EvidenceDocument:
			id, err := uuid.Parse(strings.TrimSpace(it.DocumentID))
			if err != nil {
				return nil, fmt.Sprintf("Evidence %d: document_id is not a valid id.", n), nil
			}
			doc, ok := docs[id]
			if !ok {
				if doc, err = openableDocument(db, tc, id); err != nil {
					return nil, "", err
				}
				docs[id] = doc
			}
			if doc == nil {
				return nil, fmt.Sprintf("Evidence %d: no document with that id is available to you.", n), nil
			}
			did := doc.ID
			out = append(out, proposals.Evidence{
				Kind: proposals.EvidenceDocument, DocumentID: &did, Version: doc.Version, Page: max(it.Page, 0),
				Title: clipText(doc.Title, maxFieldRunes), Quote: quote,
			})
		case proposals.EvidenceProfile:
			field := strings.TrimSpace(it.Field)
			if field == "" {
				return nil, fmt.Sprintf("Evidence %d: a profile source needs its field.", n), nil
			}
			out = append(out, proposals.Evidence{Kind: proposals.EvidenceProfile, Field: field, Quote: quote})
		}
	}
	return out, "", nil
}

// serverToolStep is the step kind the runner stores web results under.
const serverToolStep = "SERVER_TOOL"

// webSources maps each page URL web tools returned in this run to its
// evidence (with the step id). A fetched page wins over a search result,
// because only the fetch step holds the page text a quote is checked against.
func webSources(db *gorm.DB, tc agents.ToolContext) (map[string]proposals.Evidence, error) {
	out := map[string]proposals.Evidence{}
	if tc.RunID == uuid.Nil {
		return out, nil
	}
	var steps []models.AgentStep
	if err := db.Select("id", "name", "sources", "seq").
		Where("tenant_id = ? AND run_id = ? AND kind = ? AND is_error = ?", tc.Actor.TenantID, tc.RunID, serverToolStep, false).
		Order("seq DESC").Limit(1000).Find(&steps).Error; err != nil {
		return nil, err
	}
	fetched := map[string]bool{}
	for _, s := range steps {
		var evs []proposals.Evidence
		if err := json.Unmarshal([]byte(s.Sources), &evs); err != nil {
			continue
		}
		isFetch := s.Name == "web_fetch"
		for _, ev := range evs {
			if ev.Kind != proposals.EvidenceWeb || ev.URL == "" {
				continue
			}
			k := normalURL(ev.URL)
			_, seen := out[k]
			if seen && (fetched[k] || !isFetch) {
				continue // newest wins, and a fetch beats a search
			}
			id := s.ID
			ev.StepID = &id
			ev.Quote = ""
			out[k] = ev
			if isFetch {
				fetched[k] = true
			}
		}
	}
	return out, nil
}

// openableDocument loads a live document of the tenant the starting user may
// open, or nil.
func openableDocument(db *gorm.DB, tc agents.ToolContext, id uuid.UUID) (*models.Document, error) {
	u := tc.Actor.User
	if u == nil || u.TenantID != tc.Actor.TenantID {
		return nil, nil
	}
	var doc models.Document
	err := db.Where("tenant_id = ? AND id = ? AND status <> ?", tc.Actor.TenantID, id, "deleted").First(&doc).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !services.CanAccessDocument(db.Session(&gorm.Session{NewDB: true}), u, &doc) {
		return nil, nil
	}
	return &doc, nil
}

// loadRun reads the run the tool is called in, if any.
func loadRun(db *gorm.DB, tc agents.ToolContext) (models.AgentRun, bool, error) {
	var run models.AgentRun
	if tc.RunID == uuid.Nil {
		return run, false, nil
	}
	err := db.Select("id", "feature", "subject_kind", "subject_id").
		Where("tenant_id = ? AND id = ?", tc.Actor.TenantID, tc.RunID).First(&run).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return run, false, nil
	}
	return run, err == nil, err
}

// normalURL makes two spellings of one address compare equal: scheme and host
// case, a trailing slash and the fragment do not matter.
func normalURL(raw string) string {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return strings.ToLower(strings.TrimRight(raw, "/"))
	}
	u.Scheme, u.Host = strings.ToLower(u.Scheme), strings.ToLower(u.Host)
	u.Fragment, u.RawFragment = "", ""
	u.Path, u.RawPath = strings.TrimRight(u.Path, "/"), ""
	return u.String()
}
