package captures

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"backend/models"
	"backend/modules/profiles"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Trust basis values and the numeric trust ValueIQ reads from them.
const (
	BasisUserEntered = "USER_ENTERED"      // typed by the user (form, or added during review)
	BasisUserEdited  = "USER_EDITED"       // the user changed what the AI proposed
	BasisUserAccept  = "USER_CONFIRMED_AI" // the user confirmed what the AI proposed
)

// SourceTrust is how far a confirmed value is trusted. A person typing it or
// correcting it is the strongest evidence. A confirmed AI value is weaker, by method:
// a printed card is read more reliably than speech.
func SourceTrust(method, basis string) float64 {
	switch basis {
	case BasisUserEntered, BasisUserEdited:
		return 1.0
	}
	switch method {
	case MethodCard:
		return 0.9
	case MethodNote:
		return 0.85
	case MethodVoice:
		return 0.8
	}
	return 0.8
}

// DecisionRequired is returned (and nothing is saved) when a person or company
// looks like an existing record and the reviewer has not said what to do.
type DecisionRequired struct {
	Entity string // "person" | "company"
	Match  *profiles.MatchResult
}

func (e *DecisionRequired) Error() string {
	return "this " + e.Entity + " looks like an existing record: choose whether to link to it or create a new one"
}

// ConfirmResult is the outcome of a confirmation. It is stored on the capture,
// so repeating the request returns the same answer.
type ConfirmResult struct {
	CaptureID        uuid.UUID  `json:"capture_id"`
	Status           string     `json:"status"`
	PersonID         *uuid.UUID `json:"person_id"`
	CompanyID        *uuid.UUID `json:"company_id"`
	PersonOutcome    string     `json:"person_outcome"`  // CREATED | LINKED | SKIPPED
	CompanyOutcome   string     `json:"company_outcome"` // CREATED | LINKED | SKIPPED
	Saved            int        `json:"saved"`           // values written to profiles as confirmed
	Suggested        int        `json:"suggested"`       // untouched AI values stored as suggestions
	Signals          int        `json:"signals"`
	AlreadyConfirmed bool       `json:"already_confirmed"`
}

type item struct {
	ID        string
	Spec      FieldSpec
	Value     string
	Conf      *float64 // the model's confidence; nil for typed values
	Origin    string
	Confirmed bool
	Basis     string
	Overwrite bool
	Skip      bool
	Done      bool
	Protected bool // flagged as a possible protected category
}

// Confirm saves a reviewed capture. It runs in one transaction under a row lock
// on the capture: a second tap, or a second request arriving at the same time,
// waits for the first and then receives the stored result.
func (s *Service) Confirm(db *gorm.DB, actor profiles.Actor, id uuid.UUID, in Draft) (*ConfirmResult, error) {
	if err := validateDraft(in); err != nil {
		return nil, err
	}
	var res *ConfirmResult
	err := clean(db).Transaction(func(tx *gorm.DB) error {
		var c models.Capture
		if err := clean(tx).Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND id = ?", actor.TenantID, id).First(&c).Error; err != nil {
			return ErrNotFound
		}
		if err := profiles.LockWrites(tx, actor.TenantID); err != nil {
			return err
		}
		r, err := s.commit(tx, actor, &c, in)
		res = r
		return err
	})
	if err != nil {
		return nil, err
	}
	s.companyCaptured(db, actor, res)
	if res != nil && !res.AlreadyConfirmed {
		// the recording has served its purpose
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		// only recordings go: the card photo stays as evidence for the confirmed values
		var audio int64
		clean(db).Model(&models.Capture{}).Where("id = ? AND media_kind = ? AND media_key <> '' AND media_deleted_at IS NULL", id, MediaAudio).Count(&audio)
		if audio > 0 {
			clean(db).Model(&models.Capture{}).Where("id = ?", id).Update("media_delete_after", s.Now())
			_ = s.removeMedia(ctx, db, id)
		}
	}
	return res, nil
}

// commit does the work of Confirm inside the caller's transaction.
func (s *Service) commit(tx *gorm.DB, actor profiles.Actor, c *models.Capture, in Draft) (*ConfirmResult, error) {
	switch c.Status {
	case StatusConfirmed:
		var r ConfirmResult
		if json.Unmarshal([]byte(c.Result), &r) != nil {
			return nil, conflict("this capture was already confirmed")
		}
		r.AlreadyConfirmed = true
		return &r, nil
	case StatusRejected:
		return nil, conflict("this capture was rejected")
	case StatusProcessing:
		return nil, conflict("the capture is still being read")
	}

	items, err := buildItems(c, in)
	if err != nil {
		return nil, err
	}
	e := &engine{tx: tx, actor: actor, c: c, items: items, in: in,
		src: profiles.SourceInput{Type: c.Method, Ref: c.ID.String(), Status: profiles.StatusConfirmed}}

	if err := e.resolveCompany(); err != nil {
		return nil, err
	}
	if err := e.resolvePerson(); err != nil {
		return nil, err
	}
	if e.personID == nil && e.companyID == nil {
		return nil, invalid("there is no person or company to save this to: confirm a name, or link to an existing record")
	}
	if err := e.applyRemaining(); err != nil {
		return nil, err
	}
	if err := e.linkPersonToCompany(); err != nil {
		return nil, err
	}
	if err := e.timeline(); err != nil {
		return nil, err
	}
	if err := e.signals(); err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	res := &ConfirmResult{CaptureID: c.ID, Status: StatusConfirmed, PersonID: e.personID, CompanyID: e.companyID,
		PersonOutcome: orSkipped(e.personOutcome), CompanyOutcome: orSkipped(e.companyOutcome),
		Saved: e.saved, Suggested: e.suggested, Signals: e.signalCount}
	rb, _ := json.Marshal(res)
	u := actor.UserID
	if err := clean(tx).Model(c).Updates(map[string]interface{}{
		"status": StatusConfirmed, "confirmed_at": now, "confirmed_by": &u, "contact_id": e.personID, "account_id": e.companyID,
		"result": string(rb), "review": "",
	}).Error; err != nil {
		return nil, err
	}
	keys, edited := []string{}, []string{}
	for _, it := range e.items {
		if it.Confirmed && !it.Skip {
			keys = append(keys, it.Spec.Key)
			if it.Basis == BasisUserEdited {
				edited = append(edited, it.Spec.Key)
			}
		}
	}
	sort.Strings(keys)
	sort.Strings(edited)
	if err := audit(tx, actor, "CAPTURE_CONFIRM", c.ID, map[string]interface{}{
		"method": c.Method, "fields": keys, "edited_fields": edited,
		"person_id": ptrStr(e.personID), "company_id": ptrStr(e.companyID),
		"person_outcome": res.PersonOutcome, "company_outcome": res.CompanyOutcome,
		"saved": e.saved, "suggested": e.suggested, "signals": e.signalCount,
	}); err != nil {
		return nil, err
	}
	return res, nil
}

func orSkipped(s string) string {
	if s == "" {
		return "SKIPPED"
	}
	return s
}

func ptrStr(id *uuid.UUID) string {
	if id == nil {
		return ""
	}
	return id.String()
}

// buildItems turns the AI's proposals and the reviewer's decisions into the
// values to save. Rules:
//   - accept: the AI value, saved as confirmed (basis USER_CONFIRMED_AI)
//   - edit: the reviewer's value, confirmed (USER_EDITED); an empty edit rejects it
//   - reject: dropped
//   - no decision: untouched; stored only as an AI suggestion, never as confirmed
//   - a field the AI did not propose, added by the reviewer: confirmed (USER_ENTERED)
func buildItems(c *models.Capture, in Draft) ([]*item, error) {
	var ext Extraction
	if c.Extraction != "" {
		_ = json.Unmarshal([]byte(c.Extraction), &ext)
	}
	byID := map[string]ExtractedField{}
	for _, f := range ext.Fields {
		byID[f.ID] = f
	}
	decisions := map[string]DraftField{}
	for _, d := range in.Fields {
		if d.ID == "" {
			return nil, invalid("every decision needs an id")
		}
		if _, dup := decisions[d.ID]; dup {
			return nil, invalid("field %s appears twice", d.ID)
		}
		decisions[d.ID] = d
	}
	items := []*item{}
	for _, f := range ext.Fields {
		spec := fieldByKey[f.Key]
		conf := f.Confidence
		it := &item{ID: f.ID, Spec: spec, Value: f.Value, Conf: &conf, Origin: f.Origin, Protected: f.Protected}
		if d, ok := decisions[f.ID]; ok {
			switch d.Action {
			case "reject":
				it.Skip = true
			case "accept":
				it.Confirmed, it.Basis, it.Overwrite = true, BasisUserAccept, d.Overwrite
			case "edit":
				v := cleanValue(spec, d.Value)
				if v == "" {
					it.Skip = true
				} else {
					it.Value, it.Confirmed, it.Basis, it.Overwrite = v, true, BasisUserEdited, true
				}
			}
		}
		items = append(items, it)
	}
	manual := 0
	for _, d := range in.Fields {
		if _, ok := byID[d.ID]; ok {
			continue
		}
		spec, ok := fieldByKey[d.Key]
		if !ok {
			return nil, invalid("unknown field %q", d.Key)
		}
		if d.Action == "reject" {
			continue
		}
		v := cleanValue(spec, d.Value)
		if v == "" {
			return nil, invalid("%s needs a value", spec.Label)
		}
		manual++
		origin := "added by hand"
		if c.Method == MethodForm {
			origin = "lead form"
		}
		items = append(items, &item{ID: fmt.Sprintf("m%d", manual), Spec: spec, Value: v, Origin: origin, Confirmed: true, Basis: BasisUserEntered, Overwrite: d.Overwrite})
	}
	// one confirmed value per single-valued key: typed or edited beats accepted AI, then the later one
	for _, spec := range Fields {
		if spec.Repeatable {
			continue
		}
		var keep *item
		for _, it := range items {
			if it.Spec.Key != spec.Key || it.Skip || !it.Confirmed {
				continue
			}
			if keep == nil || rank(it.Basis) >= rank(keep.Basis) {
				if keep != nil {
					keep.Skip = true
				}
				keep = it
			} else {
				it.Skip = true
			}
		}
		if keep != nil { // an unconfirmed duplicate of a confirmed key is redundant
			for _, it := range items {
				if it.Spec.Key == spec.Key && !it.Confirmed && !it.Skip {
					it.Skip = true
				}
			}
		}
	}
	return items, nil
}

func rank(basis string) int {
	if basis == BasisUserAccept {
		return 0
	}
	return 1
}

type engine struct {
	tx    *gorm.DB
	actor profiles.Actor
	c     *models.Capture
	items []*item
	in    Draft
	src   profiles.SourceInput

	personID, companyID           *uuid.UUID
	personOutcome, companyOutcome string
	saved, suggested, signalCount int
}

// val returns the first value for key, confirmed values first.
func (e *engine) val(key string, confirmedOnly bool) string {
	for _, it := range e.items {
		if it.Spec.Key == key && !it.Skip && it.Confirmed {
			return it.Value
		}
	}
	if !confirmedOnly {
		for _, it := range e.items {
			if it.Spec.Key == key && !it.Skip {
				return it.Value
			}
		}
	}
	return ""
}

func (e *engine) markDone(entity string, fields ...string) {
	for _, it := range e.items {
		if it.Spec.Entity != entity || it.Skip || !it.Confirmed || it.Overwrite {
			continue
		}
		for _, f := range fields {
			if it.Spec.Profile == f {
				it.Done = true
			}
		}
	}
}

func (e *engine) existingCompany(id uuid.UUID) error {
	var n int64
	clean(e.tx).Model(&models.Account{}).Where("tenant_id = ? AND id = ? AND merged_into_id IS NULL", e.actor.TenantID, id).Count(&n)
	if n == 0 {
		return invalid("the company to link to was not found")
	}
	return nil
}

func (e *engine) existingPerson(id uuid.UUID) error {
	var n int64
	clean(e.tx).Model(&models.Contact{}).Where("tenant_id = ? AND id = ? AND merged_into_id IS NULL", e.actor.TenantID, id).Count(&n)
	if n == 0 {
		return invalid("the person to link to was not found")
	}
	return nil
}

// personIsCandidate reports whether id is among the duplicate candidates for the values being saved.
func (e *engine) personIsCandidate(id uuid.UUID) bool {
	m, err := profiles.MatchPerson(e.tx, e.actor.TenantID, profiles.PersonMatchInput{
		FirstName: e.val("person_first_name", false), LastName: e.val("person_last_name", false),
		Email: e.val("person_email", false), Phone: e.val("person_phone", false), CompanyID: e.companyID, Masked: e.actor.Masked(),
	})
	return err == nil && hasCandidate(m, id)
}

func (e *engine) companyIsCandidate(id uuid.UUID) bool {
	m, err := profiles.MatchCompany(e.tx, e.actor.TenantID, profiles.CompanyMatchInput{
		Name: e.val("company_name", false), Website: e.val("company_website", false), Phone: e.val("company_phone", false),
		Email: e.val("company_email", false), Masked: e.actor.Masked(),
	})
	return err == nil && hasCandidate(m, id)
}

func hasCandidate(m *profiles.MatchResult, id uuid.UUID) bool {
	if m == nil {
		return false
	}
	for _, c := range m.Candidates {
		if c.ID == id {
			return true
		}
	}
	return false
}

func (e *engine) hasItems(entity string) bool {
	for _, it := range e.items {
		if it.Spec.Entity == entity && !it.Skip {
			return true
		}
	}
	return false
}

func (e *engine) resolveCompany() error {
	ch := e.in.Company
	switch ch.Action {
	case "skip":
		return nil
	case "link":
		id, _ := uuid.Parse(ch.ID)
		if err := e.existingCompany(id); err != nil {
			return err
		}
		if !ch.Pick && !e.companyIsCandidate(id) {
			return conflict("the company you chose no longer matches what you entered; review the matches again")
		}
		e.companyID, e.companyOutcome = &id, "LINKED"
		return nil
	}
	name := e.val("company_name", true)
	if name == "" {
		if ch.Action == "create" {
			return invalid("confirm the company name before creating it")
		}
		return nil // nothing confirmed about a company: leave it for later
	}
	res, err := profiles.CreateCompany(e.tx, e.actor, profiles.CompanyInput{
		Name: name, Website: e.val("company_website", true), Phone: e.val("company_phone", true),
		Email: e.val("company_email", true), Address: e.val("company_address", true),
	}, profiles.CreateOptions{ConfirmCreate: ch.Action == "create", Source: e.src})
	if err != nil {
		return err
	}
	switch res.Outcome {
	case profiles.OutcomePossible:
		return &DecisionRequired{Entity: "company", Match: res.Match}
	case profiles.OutcomeCreated:
		e.companyOutcome = "CREATED"
	default:
		e.companyOutcome = "LINKED"
	}
	id := res.ID
	e.companyID = &id
	e.markDone(entCompany, "name", "website", "phone", "email", "address")
	return nil
}

func (e *engine) resolvePerson() error {
	ch := e.in.Person
	switch ch.Action {
	case "skip":
		return nil
	case "link":
		id, _ := uuid.Parse(ch.ID)
		if err := e.existingPerson(id); err != nil {
			return err
		}
		if !ch.Pick && !e.personIsCandidate(id) {
			return conflict("the person you chose no longer matches what you entered; review the matches again")
		}
		e.personID, e.personOutcome = &id, "LINKED"
		return nil
	}
	first, last := e.val("person_first_name", true), e.val("person_last_name", true)
	if first == "" && last == "" {
		if ch.Action == "create" {
			return invalid("confirm the person's name before creating them")
		}
		return nil
	}
	res, err := profiles.CreatePerson(e.tx, e.actor, profiles.PersonInput{
		FirstName: first, LastName: last, Title: e.val("person_title", true),
		Email: e.val("person_email", true), Phone: e.val("person_phone", true), CompanyID: e.companyID,
	}, profiles.CreateOptions{ConfirmCreate: ch.Action == "create", Source: e.src})
	if err != nil {
		return err
	}
	switch res.Outcome {
	case profiles.OutcomePossible:
		return &DecisionRequired{Entity: "person", Match: res.Match}
	case profiles.OutcomeCreated:
		e.personOutcome = "CREATED"
	default:
		e.personOutcome = "LINKED"
	}
	id := res.ID
	e.personID = &id
	e.markDone(entPerson, "first_name", "last_name", "title", "email", "phone")
	return nil
}

// target says where a field is written: person fields to the person; when there
// is no person, the free-text person fields are kept on the company's notes.
func (e *engine) target(it *item) (entityType string, id uuid.UUID, field string, ok bool) {
	switch it.Spec.Entity {
	case entCompany:
		if e.companyID != nil {
			return profiles.EntityCompany, *e.companyID, it.Spec.Profile, true
		}
	case entPerson:
		if e.personID != nil {
			return profiles.EntityPerson, *e.personID, it.Spec.Profile, true
		}
		if it.Spec.Text && e.companyID != nil {
			return profiles.EntityCompany, *e.companyID, "notes", true
		}
	}
	return "", uuid.Nil, "", false
}

type write struct {
	entityType string
	id         uuid.UUID
	field      string
	items      []*item
}

// applyRemaining writes every confirmed value not already saved by the create
// calls, and stores untouched AI values as suggestions.
func (e *engine) applyRemaining() error {
	groups := map[string]*write{}
	order := []string{}
	var suggestions []*item
	for _, it := range e.items {
		if it.Skip || it.Done || it.Spec.Profile == "" {
			continue
		}
		if !it.Confirmed {
			if it.Conf != nil && *it.Conf >= 0.5 && !it.Protected {
				suggestions = append(suggestions, it)
			}
			continue
		}
		et, id, field, ok := e.target(it)
		if !ok {
			continue
		}
		k := et + "|" + id.String() + "|" + field
		if groups[k] == nil {
			groups[k] = &write{entityType: et, id: id, field: field}
			order = append(order, k)
		}
		groups[k].items = append(groups[k].items, it)
	}
	for _, k := range order {
		if err := e.saveConfirmed(groups[k]); err != nil {
			return err
		}
	}
	for _, it := range suggestions {
		et, id, field, ok := e.target(it)
		if !ok {
			continue
		}
		prefix := ""
		if et == profiles.EntityCompany && it.Spec.Entity == entPerson {
			prefix = it.Spec.Label + ": "
		}
		r, err := profiles.SaveFieldValue(e.tx, e.actor, et, id, field, prefix+it.Value, profiles.SourceInput{
			Type: e.c.Method, Ref: e.c.ID.String(), Status: profiles.StatusAISuggested, Confidence: *it.Conf, StoreOnly: true,
		})
		if err != nil {
			return err
		}
		if !r.Skipped {
			e.suggested++
		}
	}
	return nil
}

func (e *engine) saveConfirmed(w *write) error {
	vals := []string{}
	overwrite := false
	for _, it := range w.items {
		v := it.Value
		if w.entityType == profiles.EntityCompany && it.Spec.Entity == entPerson {
			v = it.Spec.Label + ": " + v
		}
		vals = append(vals, v)
		overwrite = overwrite || it.Overwrite || it.Basis == BasisUserEdited
	}
	value := strings.Join(vals, "; ")
	cur := currentValue(e.tx, e.actor.TenantID, w.entityType, w.id, w.field)
	fillOnly := false
	switch {
	case isTextField(w.entityType, w.field):
		low := strings.ToLower(cur)
		if cur != "" && strings.Contains(low, strings.ToLower(value)) && !profiles.CurrentIsAI(e.tx, e.actor.TenantID, w.entityType, w.id, w.field) {
			e.saved += len(w.items)
			return nil // already there
		}
		if cur != "" {
			value = cur + "\n" + value
		}
	case strings.EqualFold(strings.TrimSpace(cur), value) && !profiles.CurrentIsAI(e.tx, e.actor.TenantID, w.entityType, w.id, w.field):
		e.saved += len(w.items)
		return nil
	case cur != "" && !overwrite:
		fillOnly = true // keep the existing value; the new one is stored as an alternative
	}
	src := e.src
	src.FillOnly = fillOnly
	if _, err := profiles.SaveFieldValue(e.tx, e.actor, w.entityType, w.id, w.field, value, src); err != nil {
		return err
	}
	e.saved += len(w.items)
	return nil
}

func isTextField(entityType, field string) bool {
	switch field {
	case "stated_needs", "commitments", "notes":
		return true
	}
	return false
}

// currentValue reads a profile field of a person or company.
func currentValue(tx *gorm.DB, tenant, entityType string, id uuid.UUID, field string) string {
	if entityType == profiles.EntityPerson {
		var c models.Contact
		if clean(tx).Where("tenant_id = ? AND id = ?", tenant, id).First(&c).Error != nil {
			return ""
		}
		switch field {
		case "first_name":
			return c.FirstName
		case "last_name":
			return c.LastName
		case "title":
			return c.JobTitle
		case "email":
			return c.Email
		case "phone":
			return c.Phone
		case "stated_needs":
			return c.StatedNeeds
		case "commitments":
			return c.Commitments
		case "notes":
			return c.Notes
		}
		return ""
	}
	var a models.Account
	if clean(tx).Where("tenant_id = ? AND id = ?", tenant, id).First(&a).Error != nil {
		return ""
	}
	switch field {
	case "name":
		return a.Name
	case "website":
		return a.Website
	case "phone":
		return a.Phone
	case "email":
		return a.Email
	case "address":
		return a.Address
	case "notes":
		return a.Notes
	}
	return ""
}

// linkPersonToCompany makes sure the person is linked to the company. The new
// link is primary only when the person has no other active company.
func (e *engine) linkPersonToCompany() error {
	if e.personID == nil || e.companyID == nil {
		return nil
	}
	var existing int64
	clean(e.tx).Model(&models.PersonCompanyLink{}).
		Where("tenant_id = ? AND contact_id = ? AND account_id = ? AND end_date IS NULL", e.actor.TenantID, *e.personID, *e.companyID).Count(&existing)
	if existing > 0 {
		return nil
	}
	var others int64
	clean(e.tx).Model(&models.PersonCompanyLink{}).
		Where("tenant_id = ? AND contact_id = ? AND end_date IS NULL", e.actor.TenantID, *e.personID).Count(&others)
	_, err := profiles.AddLink(e.tx, e.actor, profiles.LinkInput{
		ContactID: *e.personID, AccountID: *e.companyID,
		Title: currentValue(e.tx, e.actor.TenantID, profiles.EntityPerson, *e.personID, "title"), IsPrimary: others == 0,
	})
	return err
}

var methodKind = map[string][2]string{
	MethodForm:  {"LEAD_FORM", "Lead form"},
	MethodCard:  {"CARD_SCAN", "Card read"},
	MethodVoice: {"VOICE_NOTE", "Voice debrief"},
	MethodNote:  {"NOTE", "Quick note"},
}

// timelineSummary is the one-line timeline entry: "Card read, 18:05 · Mulungushi Expo 2026".
// It names the method, the time on the capturing user's clock and the event, and holds no captured content.
func timelineSummary(c *models.Capture) string {
	label := methodKind[c.Method][1]
	at := c.CreatedAt.UTC().Add(time.Duration(c.TZOffset) * time.Minute)
	s := label + ", " + at.Format("15:04")
	if c.EventName != "" {
		s += " · " + c.EventName
	}
	return s
}

func (e *engine) timeline() error {
	_, err := profiles.AddInteraction(e.tx, e.actor, profiles.InteractionInput{
		ContactID: e.personID, AccountID: e.companyID, Kind: methodKind[e.c.Method][0], Summary: timelineSummary(e.c),
		SourceType: e.c.Method, SourceRef: e.c.ID.String(), OccurredAt: e.c.CreatedAt,
	})
	return err
}

// signals records each confirmed fact once, with everything ValueIQ needs.
func (e *engine) signals() error {
	now := time.Now().UTC()
	for _, it := range e.items {
		if it.Skip || !it.Confirmed {
			continue
		}
		captureID := e.c.ID
		s := models.LeadSignal{
			TenantBaseModel: models.TenantBaseModel{TenantID: e.actor.TenantID},
			CaptureID: &captureID, OriginKind: models.SignalOriginCapture, OriginID: captureID, ItemID: it.ID, SignalType: it.Spec.Signal, Field: it.Spec.Key, ProfileField: it.Spec.Profile,
			Value: it.Value, SourceType: e.c.Method, SourceTrust: SourceTrust(e.c.Method, it.Basis), TrustBasis: it.Basis,
			AIConfidence: it.Conf, Origin: it.Origin, LeadSource: e.c.EventName,
			CapturedAt: e.c.CreatedAt, ConfirmedAt: now, ConfirmedBy: e.actor.UserID,
		}
		switch it.Spec.Entity {
		case entCompany:
			s.AccountID = e.companyID
		case entPerson:
			s.ContactID, s.AccountID = e.personID, e.companyID
		default:
			s.ContactID, s.AccountID = e.personID, e.companyID
		}
		if err := clean(e.tx).Create(&s).Error; err != nil {
			return err
		}
		e.signalCount++
	}
	return nil
}

// ---- form capture ----

// FormInput is the short lead form: person and company, plus optional sections.
type FormInput struct {
	ClientKey string
	EventName string
	TZOffset  int
	Values    map[string]string // allowed capture keys: person_first_name ... note
	Person    EntityChoice
	Company   EntityChoice
}

// SubmitForm saves a lead form straight away, still through duplicate matching.
// If the person or company looks like an existing record and no choice was made,
// nothing is saved and a *DecisionRequired error is returned. Sending the same
// ClientKey again returns the original result.
func (s *Service) SubmitForm(db *gorm.DB, actor profiles.Actor, in FormInput) (*ConfirmResult, error) {
	if in.ClientKey != "" && !clientKeyRe.MatchString(in.ClientKey) {
		return nil, invalid("invalid client key")
	}
	d := Draft{Person: in.Person, Company: in.Company}
	keys := make([]string, 0, len(in.Values))
	for k := range in.Values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for i, k := range keys {
		spec, ok := fieldByKey[k]
		if !ok {
			return nil, invalid("unknown field %q", k)
		}
		if strings.TrimSpace(in.Values[k]) == "" {
			continue
		}
		if cleanValue(spec, in.Values[k]) == "" {
			return nil, invalid("%s is not valid", spec.Label)
		}
		d.Fields = append(d.Fields, DraftField{ID: fmt.Sprintf("form%d", i+1), Key: k, Action: "accept", Value: in.Values[k]})
	}
	if err := validateDraft(d); err != nil {
		return nil, err
	}
	if len(d.Fields) == 0 && d.Person.Action != "link" && d.Company.Action != "link" {
		return nil, invalid("enter at least a name or a company")
	}
	var res *ConfirmResult
	err := clean(db).Transaction(func(tx *gorm.DB) error {
		if err := profiles.LockWrites(tx, actor.TenantID); err != nil {
			return err
		}
		var c models.Capture
		if in.ClientKey != "" {
			if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtext(?), hashtext(?))", actor.TenantID, "capture:"+actor.UserID.String()+":"+in.ClientKey).Error; err != nil {
				return err
			}
			err := clean(tx).Where("tenant_id = ? AND created_by = ? AND client_key = ?", actor.TenantID, actor.UserID, in.ClientKey).First(&c).Error
			if err == nil {
				r, cerr := s.commit(tx, actor, &c, d) // CONFIRMED: returns the stored result
				res = r
				return cerr
			}
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
		}
		c = models.Capture{
			TenantBaseModel: models.TenantBaseModel{TenantID: actor.TenantID},
			CreatedBy:       actor.UserID, ClientKey: in.ClientKey, Method: MethodForm, Status: StatusNeedsReview, AIStatus: AINone,
			EventName: cleanEvent(in.EventName), TZOffset: clampTZ(in.TZOffset),
		}
		if err := clean(tx).Create(&c).Error; err != nil {
			return err
		}
		if err := audit(tx, actor, "CAPTURE_CREATE", c.ID, map[string]interface{}{"method": MethodForm, "has_event": c.EventName != ""}); err != nil {
			return err
		}
		r, cerr := s.commit(tx, actor, &c, d)
		res = r
		return cerr
	})
	if err != nil {
		return nil, err
	}
	s.companyCaptured(db, actor, res)
	return res, nil
}
