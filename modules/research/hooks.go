package research

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"backend/models"
	"backend/modules/profiles"
	"backend/modules/proposals"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Hooks returns the approval hooks of the research proposal types.
//
// Every hook takes the company from the proposal's subject, never from the
// content, so neither the model nor a reviewer edit can change which company
// is written to. Content is decoded strictly: an edit that adds a key (such
// as a record id) is rejected.
func Hooks() []proposals.ApprovalHook {
	return []proposals.ApprovalHook{fieldHook{}, fieldHook{note: true}, personHook{}, signalHook{}, pepHook{}, contactHook{}}
}

// Content limits.
const (
	maxNameRunes  = 100
	maxShortRunes = 300
	maxValueRunes = 2000
	maxNotesRunes = 4000
	maxNoteRunes  = 1000
)

// Signal trust, as CaptureIQ uses it: a value a person corrected is fully
// trusted, a confirmed AI value a little less.
const (
	basisUserEdited  = "USER_EDITED"
	basisUserConfirm = "USER_CONFIRMED_AI"
	trustEdited      = 1.0
	trustConfirmed   = 0.8
	signalSource     = "RESEARCH"
)

// decodeStrict reads content into v; unknown keys and trailing data are errors.
func decodeStrict(raw json.RawMessage, v any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("the content does not have the expected fields: %v", err)
	}
	if dec.More() {
		return errors.New("the content has extra data")
	}
	return nil
}

// checkText validates one text value.
func checkText(name, v string, max int, required bool) error {
	t := strings.TrimSpace(v)
	if required && t == "" {
		return fmt.Errorf("%s is required", name)
	}
	if utf8.RuneCountInString(t) > max {
		return fmt.Errorf("%s is too long (at most %d characters)", name, max)
	}
	if profiles.ContainsMask(t) {
		return fmt.Errorf("%s contains a hidden value placeholder", name)
	}
	for _, r := range t {
		if unicode.IsControl(r) && r != '\n' && r != '\t' && r != '\r' {
			return fmt.Errorf("%s contains control characters", name)
		}
	}
	return nil
}

// parseDay reads "" (no date) or YYYY-MM-DD.
func parseDay(name, v string) (*time.Time, error) {
	v = strings.TrimSpace(v)
	if v == "" {
		return nil, nil
	}
	d, err := time.Parse("2006-01-02", v)
	if err != nil {
		return nil, fmt.Errorf("%s must be a date written YYYY-MM-DD, or empty", name)
	}
	if d.Year() < 1900 {
		return nil, fmt.Errorf("%s is too far in the past", name)
	}
	return &d, nil
}

func today() time.Time {
	n := time.Now().UTC()
	return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, time.UTC)
}

func oneOf(v string, set []string) bool {
	for _, s := range set {
		if v == s {
			return true
		}
	}
	return false
}

// conflictf is an approval that cannot go ahead as it stands. The proposals
// handler shows its message to the reviewer (409).
func conflictf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", profiles.ErrConflict, fmt.Sprintf(format, args...))
}

var errCompanyGone = conflictf("The company of this suggestion no longer exists or was merged into another company. Nothing was saved. Deny this suggestion and research the remaining company.")

// companyOf checks the proposal is about a live company of the reviewer's
// tenant and takes the profile write locks in the global order (advisory
// locks first, then the company row). share takes the company row FOR SHARE;
// callers that update the company row itself pass false and let the profiles
// write lock it FOR UPDATE.
func companyOf(tx *gorm.DB, actor profiles.Actor, p *models.Proposal, share bool) (uuid.UUID, error) {
	if p.SubjectKind != SubjectAccount || p.SubjectID == nil || p.TenantID != actor.TenantID {
		return uuid.Nil, conflictf("This suggestion is not about a company. Nothing was saved.")
	}
	if err := profiles.LockWrites(tx, actor.TenantID); err != nil {
		return uuid.Nil, err
	}
	q := clean(tx)
	if share {
		q = q.Clauses(clause.Locking{Strength: "SHARE"})
	}
	var a models.Account
	err := q.Select("id").Where("tenant_id = ? AND id = ? AND merged_into_id IS NULL", actor.TenantID, *p.SubjectID).Take(&a).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return uuid.Nil, errCompanyGone
	}
	if err != nil {
		return uuid.Nil, err
	}
	return a.ID, nil
}

func edited(p *models.Proposal) bool {
	e := strings.TrimSpace(p.Edited)
	return e != "" && e != "null"
}

// sourceLabel names where a proposal's first source is, without document
// titles (a signal may be read by people who may not open the document).
func sourceLabel(p *models.Proposal) string {
	var ev []proposals.Evidence
	_ = json.Unmarshal([]byte(p.Evidence), &ev)
	for _, e := range ev {
		switch e.Kind {
		case proposals.EvidenceWeb:
			if u, err := url.Parse(e.URL); err == nil && u.Hostname() != "" {
				return "research, web: " + u.Hostname()
			}
			return "research, web"
		case proposals.EvidenceDocument:
			return "research, document"
		}
	}
	return "research"
}

// addSignal records one approved fact. origin_kind, origin_id (the proposal)
// and item_id make it unique (ux_lead_signals_origin_item); a proposal is
// approved once, so each item is written once.
func addSignal(tx *gorm.DB, actor profiles.Actor, p *models.Proposal, s models.LeadSignal) error {
	s.TenantID = actor.TenantID
	s.OriginKind = models.SignalOriginResearch
	s.OriginID = p.ID
	s.SourceType = signalSource
	s.TrustBasis, s.SourceTrust = basisUserConfirm, trustConfirmed
	if edited(p) {
		s.TrustBasis, s.SourceTrust = basisUserEdited, trustEdited
	}
	// The AI's confidence is not copied: signals feed scoring, and confidence
	// is advisory only.
	s.AIConfidence = nil
	if s.Origin == "" {
		s.Origin = sourceLabel(p)
	}
	s.LeadSource = "Research"
	s.CapturedAt = p.CreatedAt
	if s.CapturedAt.IsZero() {
		s.CapturedAt = time.Now().UTC()
	}
	s.ConfirmedAt = time.Now().UTC()
	s.ConfirmedBy = actor.UserID
	return clean(tx).Create(&s).Error
}

// ---- research.field and research.note ----

// FieldContent is the content of a research.field or research.note proposal.
type FieldContent struct {
	Field      string `json:"field"`
	Value      string `json:"value"`
	ChangeNote string `json:"change_note"`
}

// fieldHook applies one company field. With note set it handles the sensitive
// note fields, which need profiles.view_sensitive to see and decide.
type fieldHook struct{ note bool }

func (h fieldHook) Type() string {
	if h.note {
		return TypeNote
	}
	return TypeField
}

func (h fieldHook) Permission() string {
	if h.note {
		return profiles.PermViewSensitive
	}
	return profiles.PermManage
}

func (h fieldHook) fields() []string {
	if h.note {
		return NoteFields
	}
	return CompanyFields
}

func (h fieldHook) Validate(raw json.RawMessage) error {
	var c FieldContent
	if err := decodeStrict(raw, &c); err != nil {
		return err
	}
	return c.validate(h.fields())
}

func (c FieldContent) validate(allowed []string) error {
	if !oneOf(c.Field, allowed) {
		return fmt.Errorf("field %q cannot be set by this kind of suggestion", c.Field)
	}
	max := maxValueRunes
	if oneOf(c.Field, NoteFields) {
		max = maxNotesRunes
	} else if c.Field != "address" {
		max = maxShortRunes
	}
	if err := checkText("value", c.Value, max, true); err != nil {
		return err
	}
	v := strings.TrimSpace(c.Value)
	switch c.Field {
	case "size_band":
		if !oneOf(v, profiles.SizeBands) {
			return fmt.Errorf("size_band must be one of %s", strings.Join(profiles.SizeBands, ", "))
		}
	case "website":
		if strings.ContainsAny(v, " \t\n") || !strings.Contains(v, ".") {
			return errors.New("website must be a web address such as https://example.com")
		}
	}
	return checkText("change_note", c.ChangeNote, maxNoteRunes, false)
}

// Apply saves the field as a confirmed value with source RESEARCH: the
// approval is a person's confirmation, so it replaces the recorded value the
// reviewer saw named in the change note. A COMPANY_DETAIL signal records a
// company field. Notes write no signal, because signals are visible to people
// who may not see the notes.
func (h fieldHook) Apply(tx *gorm.DB, actor profiles.Actor, p *models.Proposal, final json.RawMessage) error {
	var c FieldContent
	if err := decodeStrict(final, &c); err != nil {
		return err
	}
	if err := c.validate(h.fields()); err != nil {
		return err
	}
	companyID, err := companyOf(tx, actor, p, false)
	if err != nil {
		return err
	}
	value := strings.TrimSpace(c.Value)
	_, err = profiles.SaveFieldValue(tx, actor, profiles.EntityCompany, companyID, c.Field, value, profiles.SourceInput{
		Type: profiles.SourceResearch, Ref: p.ID.String(), Status: profiles.StatusConfirmed,
	})
	if errors.Is(err, profiles.ErrNotFound) {
		return errCompanyGone
	}
	if err != nil {
		return err
	}
	if h.note {
		return nil
	}
	return addSignal(tx, actor, p, models.LeadSignal{
		ItemID: "field:" + c.Field, SignalType: "COMPANY_DETAIL", Field: c.Field, ProfileField: c.Field,
		Value: value, AccountID: &companyID,
	})
}

// ---- research.person ----

// PersonContent is the content of a research.person proposal.
type PersonContent struct {
	FirstName  string `json:"first_name"`
	LastName   string `json:"last_name"`
	JobTitle   string `json:"job_title"`
	Department string `json:"department"`
	StartDate  string `json:"start_date"`
	Note       string `json:"note"`
}

type personHook struct{}

func (personHook) Type() string       { return TypePerson }
func (personHook) Permission() string { return profiles.PermManage }

func (personHook) Validate(raw json.RawMessage) error {
	var c PersonContent
	if err := decodeStrict(raw, &c); err != nil {
		return err
	}
	_, err := c.validate()
	return err
}

func (c PersonContent) validate() (*time.Time, error) {
	if strings.TrimSpace(c.FirstName) == "" && strings.TrimSpace(c.LastName) == "" {
		return nil, errors.New("a first or last name is required")
	}
	for _, f := range []struct {
		name, v string
		max     int
	}{{"first_name", c.FirstName, maxNameRunes}, {"last_name", c.LastName, maxNameRunes}, {"job_title", c.JobTitle, maxShortRunes},
		{"department", c.Department, maxShortRunes}, {"note", c.Note, maxNoteRunes}} {
		if err := checkText(f.name, f.v, f.max, false); err != nil {
			return nil, err
		}
	}
	for _, v := range []string{c.FirstName, c.LastName, c.JobTitle, c.Department} {
		if strings.Contains(v, "@") {
			return nil, errors.New("names and titles must not contain email addresses")
		}
	}
	start, err := parseDay("start_date", c.StartDate)
	if err != nil {
		return nil, err
	}
	if start != nil && start.After(today()) {
		return nil, errors.New("start_date cannot be in the future")
	}
	return start, nil
}

// Apply finds the person or creates them, and links them to the company with
// the start date. A person is reused only when the match is certain: the same
// name and already linked to this company. Any other similar record stops the
// approval with a message, so no duplicate is created by guesswork.
func (personHook) Apply(tx *gorm.DB, actor profiles.Actor, p *models.Proposal, final json.RawMessage) error {
	var c PersonContent
	if err := decodeStrict(final, &c); err != nil {
		return err
	}
	start, err := c.validate()
	if err != nil {
		return err
	}
	companyID, err := companyOf(tx, actor, p, true)
	if err != nil {
		return err
	}
	first, last := strings.TrimSpace(c.FirstName), strings.TrimSpace(c.LastName)
	title, dept := strings.TrimSpace(c.JobTitle), strings.TrimSpace(c.Department)
	src := profiles.SourceInput{Type: profiles.SourceResearch, Ref: p.ID.String(), Status: profiles.StatusConfirmed}

	cands, err := personCandidates(tx, actor.TenantID, first, last, companyID)
	if err != nil {
		return err
	}
	var personID uuid.UUID
	switch {
	case len(cands) == 0:
		res, err := profiles.CreatePerson(tx, actor, profiles.PersonInput{
			FirstName: first, LastName: last, Title: title, Department: dept, CompanyID: &companyID, StartDate: start,
		}, profiles.CreateOptions{ConfirmCreate: true, Source: src})
		if err != nil {
			return err
		}
		personID = res.ID
	case len(cands) == 1 && cands[0].certain:
		personID = cands[0].id
		vals := []profiles.FieldInput{}
		if title != "" {
			vals = append(vals, profiles.FieldInput{Field: "title", Value: title})
		}
		if dept != "" {
			vals = append(vals, profiles.FieldInput{Field: "department", Value: dept})
		}
		// fill-only: a value already recorded for this person is kept, and the
		// research value is stored next to it as an alternative
		fill := src
		fill.FillOnly = true
		if _, err := profiles.SaveFieldValues(tx, actor, profiles.EntityPerson, personID, vals, fill); err != nil {
			return err
		}
		if err := dateLink(tx, actor, cands[0].linkID, cands[0].linkStart, cands[0].linkTitle, start, title); err != nil {
			return err
		}
	default:
		names := []string{}
		for i, cand := range cands {
			if i >= 3 {
				break
			}
			names = append(names, cand.label)
		}
		return conflictf("This person may already be in your records: %s. Nothing was saved. Check the people on the company page, add or link the person there, then deny this suggestion.", strings.Join(names, "; "))
	}
	value := strings.TrimSpace(first + " " + last)
	if title != "" {
		value += ", " + title
	}
	return addSignal(tx, actor, p, models.LeadSignal{
		ItemID: "person", SignalType: "PERSON_DETAIL", Field: "person", Value: value,
		ContactID: &personID, AccountID: &companyID,
	})
}

type personCandidate struct {
	id        uuid.UUID
	label     string
	certain   bool
	linkID    uuid.UUID
	linkStart *time.Time
	linkTitle string
}

// personCandidates lists people of the tenant who may be this person: the
// profiles name match, plus exact normalised name matches (which the fuzzy
// match skips for very short names). A candidate is certain when the name is
// the same after normalising and they have an active link to this company.
func personCandidates(tx *gorm.DB, tenantID, first, last string, companyID uuid.UUID) ([]personCandidate, error) {
	m, err := profiles.MatchPerson(tx, tenantID, profiles.PersonMatchInput{Masked: true, FirstName: first, LastName: last, CompanyID: &companyID})
	if err != nil {
		return nil, err
	}
	nn := profiles.NormalizePersonName(first, last)
	ids := []uuid.UUID{}
	labels := map[uuid.UUID]string{}
	for _, c := range m.Candidates {
		ids = append(ids, c.ID)
		l := c.Name
		if c.CompanyName != "" {
			l += " (" + c.CompanyName + ")"
		}
		labels[c.ID] = l
	}
	if nn != "" {
		var exact []models.Contact
		if err := clean(tx).Select("id", "first_name", "last_name").
			Where("tenant_id = ? AND normalized_name = ? AND merged_into_id IS NULL", tenantID, nn).Limit(20).Find(&exact).Error; err != nil {
			return nil, err
		}
		for _, c := range exact {
			if _, ok := labels[c.ID]; !ok {
				ids = append(ids, c.ID)
				labels[c.ID] = strings.TrimSpace(c.FirstName + " " + c.LastName)
			}
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	var rows []models.Contact
	if err := clean(tx).Select("id", "normalized_name").Where("tenant_id = ? AND id IN ?", tenantID, ids).Find(&rows).Error; err != nil {
		return nil, err
	}
	sameName := map[uuid.UUID]bool{}
	for _, r := range rows {
		sameName[r.ID] = nn != "" && r.NormalizedName == nn
	}
	var links []models.PersonCompanyLink
	if err := clean(tx).Where("tenant_id = ? AND account_id = ? AND end_date IS NULL AND contact_id IN ?", tenantID, companyID, ids).
		Order("created_at").Find(&links).Error; err != nil {
		return nil, err
	}
	linked := map[uuid.UUID]models.PersonCompanyLink{}
	for _, l := range links {
		if _, ok := linked[l.ContactID]; !ok {
			linked[l.ContactID] = l
		}
	}
	out := make([]personCandidate, 0, len(ids))
	for _, id := range ids {
		c := personCandidate{id: id, label: labels[id]}
		if l, ok := linked[id]; ok && sameName[id] {
			c.certain, c.linkID, c.linkStart, c.linkTitle = true, l.ID, l.StartDate, l.Title
		}
		out = append(out, c)
	}
	return out, nil
}

// dateLink adds the start date and title to an existing active link when the
// link has none. A date or title already on the link is kept.
func dateLink(tx *gorm.DB, actor profiles.Actor, linkID uuid.UUID, linkStart *time.Time, linkTitle string, start *time.Time, title string) error {
	var in profiles.UpdateLinkInput
	changed := false
	if linkStart == nil && start != nil {
		in.StartDate, changed = start, true
	}
	if strings.TrimSpace(linkTitle) == "" && title != "" {
		in.Title, changed = &title, true
	}
	if !changed {
		return nil
	}
	_, err := profiles.UpdateLink(tx, actor, linkID, in)
	return err
}

// ---- research.signal ----

// SignalContent is the content of a research.signal proposal.
type SignalContent struct {
	SignalType string `json:"signal_type"`
	Value      string `json:"value"`
	OccurredOn string `json:"occurred_on"`
}

type signalHook struct{}

func (signalHook) Type() string       { return TypeSignal }
func (signalHook) Permission() string { return profiles.PermManage }

func (signalHook) Validate(raw json.RawMessage) error {
	var c SignalContent
	if err := decodeStrict(raw, &c); err != nil {
		return err
	}
	_, err := c.validate()
	return err
}

func (c SignalContent) validate() (*time.Time, error) {
	if !oneOf(c.SignalType, SignalTypes) {
		return nil, fmt.Errorf("signal_type must be one of %s", strings.Join(SignalTypes, ", "))
	}
	if err := checkText("value", c.Value, maxValueRunes, true); err != nil {
		return nil, err
	}
	// a TIMELINE may be in the future, so only the format is checked
	return parseDay("occurred_on", c.OccurredOn)
}

// Apply saves the signal on the company.
func (signalHook) Apply(tx *gorm.DB, actor profiles.Actor, p *models.Proposal, final json.RawMessage) error {
	var c SignalContent
	if err := decodeStrict(final, &c); err != nil {
		return err
	}
	on, err := c.validate()
	if err != nil {
		return err
	}
	companyID, err := companyOf(tx, actor, p, true)
	if err != nil {
		return err
	}
	origin := sourceLabel(p)
	if on != nil {
		origin += ", dated " + on.Format("2006-01-02")
	}
	return addSignal(tx, actor, p, models.LeadSignal{
		ItemID: "signal", SignalType: c.SignalType, Field: "signal", Value: strings.TrimSpace(c.Value),
		Origin: origin, AccountID: &companyID,
	})
}

// ---- research.pep ----

// PEPContent is the content of a research.pep proposal.
type PEPContent struct {
	PersonName   string `json:"person_name"`
	Position     string `json:"position"`
	Organisation string `json:"organisation"`
	Jurisdiction string `json:"jurisdiction"`
	MatchBasis   string `json:"match_basis"`
}

// pepHook records the decision only. It needs research.pep, a reviewer note
// to approve, and every view of a PEP proposal is audited.
type pepHook struct{}

var _ proposals.ViewAudited = pepHook{}

func (pepHook) Type() string       { return TypePEP }
func (pepHook) Permission() string { return PermPEP }
func (pepHook) AuditViews() bool   { return true }

func (pepHook) Validate(raw json.RawMessage) error {
	var c PEPContent
	if err := decodeStrict(raw, &c); err != nil {
		return err
	}
	return c.validate()
}

func (c PEPContent) validate() error {
	for _, f := range []struct {
		name, v  string
		max      int
		required bool
	}{{"person_name", c.PersonName, maxShortRunes, true}, {"position", c.Position, maxShortRunes, true},
		{"organisation", c.Organisation, maxShortRunes, false}, {"jurisdiction", c.Jurisdiction, maxShortRunes, false},
		{"match_basis", c.MatchBasis, maxNoteRunes, false}} {
		if err := checkText(f.name, f.v, f.max, f.required); err != nil {
			return err
		}
	}
	return nil
}

// Apply writes nothing: the approval itself (who, when, the note) is the
// record. It refuses an approval without a reviewer note.
func (pepHook) Apply(tx *gorm.DB, actor profiles.Actor, p *models.Proposal, final json.RawMessage) error {
	var c PEPContent
	if err := decodeStrict(final, &c); err != nil {
		return err
	}
	if err := c.validate(); err != nil {
		return err
	}
	if strings.TrimSpace(p.Reason) == "" {
		return fmt.Errorf("%w: a reviewer note is required to approve a politically exposed person match", proposals.ErrInvalid)
	}
	if p.SubjectKind != SubjectAccount || p.SubjectID == nil || p.TenantID != actor.TenantID {
		return conflictf("This suggestion is not about a company. Nothing was saved.")
	}
	return nil
}
