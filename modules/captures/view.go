package captures

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"backend/models"
	"backend/modules/deals"
	"backend/modules/profiles"
	"backend/services"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// FieldView is one proposed or confirmed value as the review screen shows it.
type FieldView struct {
	ID         string   `json:"id"`
	Key        string   `json:"key"`
	Label      string   `json:"label"`
	Entity     string   `json:"entity"`
	Value      string   `json:"value"`
	Confidence float64  `json:"confidence"`
	Uncertain  bool     `json:"uncertain"` // confidence below UncertainBelow, or a warning: highlight it
	Origin     string   `json:"origin"`    // "said at 0:12", "card, top line"
	AtSeconds  *float64 `json:"at_seconds,omitempty"`
	Warning    string   `json:"warning,omitempty"`
	Protected  bool     `json:"protected,omitempty"`
	Source     string   `json:"source"`             // always "AI": these values came from the model
	Existing   string   `json:"existing,omitempty"` // the value the chosen existing record already has
}

// CaptureView is a capture as returned to a user.
type CaptureView struct {
	ID            string                `json:"id"`
	Method        string                `json:"method"`
	Status        string                `json:"status"`
	EventName     string                `json:"event_name"`
	CreatedAt     time.Time             `json:"created_at"`
	CreatedBy     string                `json:"created_by"`
	CreatedByName string                `json:"created_by_name"`
	Mine          bool                  `json:"mine"`
	Masked        bool                  `json:"masked"` // contact details, transcript and image are hidden from this viewer
	AIStatus      string                `json:"ai_status"`
	AIError       string                `json:"ai_error"`
	AIAttempts    int                   `json:"ai_attempts"`
	CanRetry      bool                  `json:"can_retry"`
	Dictated      bool                  `json:"dictated"`
	Fields        []FieldView           `json:"fields"`
	Dropped       int                   `json:"dropped"`
	Withheld      bool                  `json:"withheld"`
	Transcript    []Segment             `json:"transcript"`
	Text          string                `json:"text"` // typed note text (not for voice)
	HasImage      bool                  `json:"has_image"`
	AudioKept     bool                  `json:"audio_kept"` // a recording is still stored (failed transcription)
	CanPlayAudio  bool                  `json:"can_play_audio"`
	AudioDeleteBy *time.Time            `json:"audio_delete_by,omitempty"`
	Draft         *Draft                `json:"draft,omitempty"`
	PersonMatch   *profiles.MatchResult `json:"person_match"`
	CompanyMatch  *profiles.MatchResult `json:"company_match"`
	Result        *ConfirmResult        `json:"result,omitempty"`
}

// ListItem is one row of the review inbox.
type ListItem struct {
	ID            string    `json:"id"`
	Method        string    `json:"method"`
	Status        string    `json:"status"`
	EventName     string    `json:"event_name"`
	CreatedAt     time.Time `json:"created_at"`
	CreatedByName string    `json:"created_by_name"`
	Mine          bool      `json:"mine"`
	AIStatus      string    `json:"ai_status"`
	AIError       string    `json:"ai_error"`
	PersonName    string    `json:"person_name"`
	CompanyName   string    `json:"company_name"`
	FieldCount    int       `json:"field_count"`
	Uncertain     int       `json:"uncertain"`
}

// RawVisible reports whether the actor may read the raw content of a capture:
// anyone with profiles.view_sensitive, or the capturing user while it is still
// unreviewed. After review a user without that permission sees the same masked
// values they see on the profile.
func RawVisible(actor profiles.Actor, c *models.Capture) bool {
	if actor.CanSeeSensitive {
		return true
	}
	if c.CreatedBy != actor.UserID {
		return false
	}
	switch c.Status {
	case StatusProcessing, StatusNeedsReview, StatusAIFailed:
		return true
	}
	return false
}

func userName(db *gorm.DB, tenant string, ids ...uuid.UUID) map[uuid.UUID]string {
	out := map[uuid.UUID]string{}
	if len(ids) == 0 {
		return out
	}
	var us []models.User
	clean(db).Select("id", "first_name", "last_name").Where("tenant_id = ? AND id IN ?", tenant, ids).Find(&us)
	for _, u := range us {
		out[u.ID] = strings.TrimSpace(u.FirstName + " " + u.LastName)
	}
	return out
}

func parseExtraction(c *models.Capture) Extraction {
	var ext Extraction
	if c.Extraction != "" {
		_ = json.Unmarshal([]byte(c.Extraction), &ext)
	}
	if ext.Fields == nil {
		ext.Fields = []ExtractedField{}
	}
	return ext
}

func parseDraft(c *models.Capture) *Draft {
	if c.Review == "" {
		return nil
	}
	var d Draft
	if json.Unmarshal([]byte(c.Review), &d) != nil {
		return nil
	}
	return &d
}

// View builds the review view of a capture for an actor. personID and companyID,
// when set, add the values those existing records already have next to each field.
func (s *Service) View(db *gorm.DB, actor profiles.Actor, c *models.Capture, personID, companyID *uuid.UUID) *CaptureView {
	raw := RawVisible(actor, c)
	ext := parseExtraction(c)
	v := &CaptureView{
		ID: c.ID.String(), Method: c.Method, Status: c.Status, EventName: c.EventName, CreatedAt: c.CreatedAt,
		CreatedBy: c.CreatedBy.String(), Mine: c.CreatedBy == actor.UserID, Masked: !raw,
		AIStatus: c.AIStatus, AIError: c.AIError, AIAttempts: c.AIAttempts, Dictated: c.Dictated,
		CanRetry: c.Status == StatusAIFailed && c.AIAttempts < maxAttempts && raw,
		Fields:   []FieldView{}, Dropped: ext.Dropped, Withheld: ext.Withheld, Transcript: []Segment{},
		HasImage:  c.MediaKind == MediaImage && c.MediaKey != "" && raw,
		AudioKept: c.MediaKind == MediaAudio && c.MediaKey != "" && c.MediaDeletedAt == nil,
	}
	v.CanPlayAudio = v.AudioKept && raw
	if v.AudioKept && c.MediaDeleteAfter != nil {
		t := *c.MediaDeleteAfter
		v.AudioDeleteBy = &t
	}
	v.CreatedByName = userName(db, actor.TenantID, c.CreatedBy)[c.CreatedBy]
	if raw {
		if c.Method == MethodNote {
			v.Text = c.RawText
		}
		if c.Segments != "" {
			_ = json.Unmarshal([]byte(c.Segments), &v.Transcript)
		}
	}
	draft := parseDraft(c)
	if raw {
		v.Draft = draft
	}
	for _, f := range ext.Fields {
		spec := fieldByKey[f.Key]
		fv := FieldView{
			ID: f.ID, Key: f.Key, Label: spec.Label, Entity: spec.Entity, Value: f.Value, Confidence: f.Confidence,
			Uncertain: f.Confidence < UncertainBelow || f.Warning != "", Origin: f.Origin, AtSeconds: f.AtSeconds, Warning: f.Warning, Protected: f.Protected, Source: "AI",
		}
		if !raw {
			fv.Value = MaskedValue(f.Key, f.Value)
			fv.AtSeconds = nil
		}
		if spec.Profile != "" {
			var et string
			var id *uuid.UUID
			if spec.Entity == entCompany {
				et, id = profiles.EntityCompany, companyID
			} else if spec.Entity == entPerson {
				et, id = profiles.EntityPerson, personID
			}
			if id != nil {
				cur := currentValue(db, actor.TenantID, et, *id, spec.Profile)
				if !raw || !actor.CanSeeSensitive {
					cur = MaskedValue(f.Key, cur)
				}
				fv.Existing = cur
			}
		}
		v.Fields = append(v.Fields, fv)
	}
	if c.Result != "" {
		var r ConfirmResult
		if json.Unmarshal([]byte(c.Result), &r) == nil {
			v.Result = &r
		}
	}
	if c.Status == StatusNeedsReview || c.Status == StatusAIFailed {
		v.PersonMatch, v.CompanyMatch = s.matches(db, actor, ext, draft)
	}
	return v
}

// matches runs ProfileIQ duplicate matching on the current values (the AI's
// proposal with the reviewer's saved edits applied). Contact details that
// matched are hidden from viewers who cannot see them.
func (s *Service) matches(db *gorm.DB, actor profiles.Actor, ext Extraction, d *Draft) (*profiles.MatchResult, *profiles.MatchResult) {
	vals := map[string]string{}
	rejected := map[string]bool{}
	edits := map[string]string{}
	if d != nil {
		for _, f := range d.Fields {
			switch f.Action {
			case "reject":
				rejected[f.ID] = true
			case "edit":
				edits[f.ID] = f.Value
			}
		}
	}
	for _, f := range ext.Fields {
		if rejected[f.ID] {
			continue
		}
		val := f.Value
		if e, ok := edits[f.ID]; ok {
			val = e
		}
		if _, set := vals[f.Key]; !set {
			vals[f.Key] = val
		}
	}
	if d != nil { // fields added by hand
		for _, f := range d.Fields {
			if f.Key != "" && f.Action != "reject" {
				if _, set := vals[f.Key]; !set {
					vals[f.Key] = f.Value
				}
			}
		}
	}
	var cm, pm *profiles.MatchResult
	var companyID *uuid.UUID
	if name := vals["company_name"]; name != "" {
		if m, err := profiles.MatchCompany(db, actor.TenantID, profiles.CompanyMatchInput{
			Name: name, Website: vals["company_website"], Phone: vals["company_phone"], Email: vals["company_email"], Masked: actor.Masked(),
		}); err == nil {
			cm = m
			if b := m.Best(); b != nil && b.Level == profiles.MatchStrong {
				id := b.ID
				companyID = &id
			}
		}
	}
	if vals["person_first_name"] != "" || vals["person_last_name"] != "" || vals["person_email"] != "" || vals["person_phone"] != "" {
		if m, err := profiles.MatchPerson(db, actor.TenantID, profiles.PersonMatchInput{
			FirstName: vals["person_first_name"], LastName: vals["person_last_name"],
			Email: vals["person_email"], Phone: vals["person_phone"], CompanyID: companyID, Masked: actor.Masked(),
		}); err == nil {
			pm = m
		}
	}
	return pm.MaskedForViewer(actor), cm.MaskedForViewer(actor)
}

// Get returns one capture view; the caller has already checked access.
func (s *Service) Get(db *gorm.DB, actor profiles.Actor, id uuid.UUID, personID, companyID *uuid.UUID) (*CaptureView, *models.Capture, error) {
	s.reapStale(db, actor.TenantID)
	c, err := s.load(db, actor.TenantID, id)
	if err != nil {
		return nil, nil, err
	}
	return s.View(db, actor, c, personID, companyID), c, nil
}

// ListInput filters the inbox.
type ListInput struct {
	Status   string // "" = open (needs review, AI failed, processing); "ALL"; or one status
	Mine     bool
	Page     int
	PageSize int
}

// OpenStatuses are the statuses that wait for a person.
var OpenStatuses = []string{StatusNeedsReview, StatusAIFailed, StatusProcessing}

func (s *Service) scope(db *gorm.DB, actor profiles.Actor, mine bool) *gorm.DB {
	q := clean(db).Model(&models.Capture{}).Where("tenant_id = ?", actor.TenantID)
	// Only users who may see sensitive values see other people's captures.
	if mine || !actor.CanSeeSensitive {
		q = q.Where("created_by = ?", actor.UserID)
	}
	return q
}

// Count is the number of captures waiting for a person (the inbox badge).
func (s *Service) Count(db *gorm.DB, actor profiles.Actor) (int64, error) {
	s.reapStale(db, actor.TenantID)
	var n int64
	err := s.scope(db, actor, false).Where("status IN ?", []string{StatusNeedsReview, StatusAIFailed}).Count(&n).Error
	return n, err
}

// List returns the inbox page.
func (s *Service) List(db *gorm.DB, actor profiles.Actor, in ListInput) ([]ListItem, int64, error) {
	s.reapStale(db, actor.TenantID)
	if in.Page < 1 {
		in.Page = 1
	}
	if in.PageSize < 1 || in.PageSize > 100 {
		in.PageSize = 25
	}
	q := s.scope(db, actor, in.Mine)
	switch in.Status {
	case "", "OPEN":
		q = q.Where("status IN ?", OpenStatuses)
	case "ALL":
	default:
		q = q.Where("status = ?", in.Status)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []models.Capture
	if err := q.Order("created_at DESC").Limit(in.PageSize).Offset((in.Page - 1) * in.PageSize).Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	ids := []uuid.UUID{}
	for _, r := range rows {
		ids = append(ids, r.CreatedBy)
	}
	names := userName(db, actor.TenantID, ids...)
	out := make([]ListItem, 0, len(rows))
	for _, r := range rows {
		ext := parseExtraction(&r)
		li := ListItem{
			ID: r.ID.String(), Method: r.Method, Status: r.Status, EventName: r.EventName, CreatedAt: r.CreatedAt,
			CreatedByName: names[r.CreatedBy], Mine: r.CreatedBy == actor.UserID, AIStatus: r.AIStatus, AIError: r.AIError,
			FieldCount: len(ext.Fields),
		}
		var first, last string
		for _, f := range ext.Fields {
			switch f.Key {
			case "person_first_name":
				first = f.Value
			case "person_last_name":
				last = f.Value
			case "company_name":
				li.CompanyName = f.Value
			}
			if f.Confidence < UncertainBelow || f.Warning != "" {
				li.Uncertain++
			}
		}
		li.PersonName = strings.TrimSpace(first + " " + last)
		out = append(out, li)
	}
	return out, total, nil
}

// SignalView is a stored signal for the profile screens.
type SignalView struct {
	ID          string     `json:"id"`
	SignalType  string     `json:"signal_type"`
	Field       string     `json:"field"`
	Value       string     `json:"value"`
	SourceType  string     `json:"source_type"`
	SourceTrust float64    `json:"source_trust"`
	TrustBasis  string     `json:"trust_basis"`
	Confidence  *float64   `json:"ai_confidence"`
	Origin      string     `json:"origin"`
	LeadSource  string     `json:"lead_source"`
	CapturedAt  time.Time  `json:"captured_at"`
	CaptureID   string     `json:"capture_id"`
	ContractID  string     `json:"contract_id,omitempty"`
	Category    string     `json:"category,omitempty"`
	ContactID   *uuid.UUID `json:"contact_id"`
	AccountID   *uuid.UUID `json:"account_id"`
}

// Signals lists confirmed signals for a person or company; sensitive values are masked for viewers without profiles.view_sensitive.
func (s *Service) Signals(db *gorm.DB, actor profiles.Actor, contactID, accountID *uuid.UUID) ([]SignalView, error) {
	q := clean(db).Where("tenant_id = ?", actor.TenantID)
	if contactID != nil {
		q = q.Where("contact_id = ?", *contactID)
	}
	if accountID != nil {
		q = q.Where("account_id = ?", *accountID)
	}
	if contactID == nil && accountID == nil {
		return nil, invalid("a person or company is required")
	}
	var rows []models.LeadSignal
	if err := q.Order("captured_at DESC, created_at DESC").Limit(500).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]SignalView, 0, len(rows))
	visible := map[uuid.UUID]bool{}
	var dealActor *deals.Actor
	for _, r := range rows {
		// a contract signal is shown only to people who may open that contract
		if r.ContractID != nil {
			ok, seen := visible[*r.ContractID]
			if !seen {
				ok = contractVisible(db, actor, *r.ContractID)
				visible[*r.ContractID] = ok
			}
			if !ok {
				continue
			}
		}
		val := r.Value
		if r.OriginKind == models.SignalOriginDeal {
			// a won deal's signal is shown only to people who may see the deal, its value only with deals.view_value
			if dealActor == nil {
				da := deals.ActorFor(db, actor)
				dealActor = &da
			}
			ok, seen := visible[r.OriginID]
			if !seen {
				_, err := deals.Load(db, *dealActor, r.OriginID)
				ok = err == nil
				visible[r.OriginID] = ok
			}
			if !ok || actor.User == nil {
				continue
			}
			if !dealActor.ViewValue && r.Field == "deal_value" {
				val = deals.MaskedAmount
			}
		}
		if !actor.CanSeeSensitive && keyIsSensitive(r.Field) {
			val = MaskedValue(r.Field, val)
		}
		if !actor.CanSeeSensitive && r.ContractID != nil {
			val = profiles.MaskContactDetails(val) // contract clauses can name people's emails and phones
		}
		out = append(out, SignalView{
			ID: r.ID.String(), SignalType: r.SignalType, Field: r.Field, Value: val, SourceType: r.SourceType, SourceTrust: r.SourceTrust,
			TrustBasis: r.TrustBasis, Confidence: r.AIConfidence, Origin: r.Origin, LeadSource: r.LeadSource, CapturedAt: r.CapturedAt,
			CaptureID: idString(r.CaptureID), ContractID: idString(r.ContractID), Category: r.Category, ContactID: r.ContactID, AccountID: r.AccountID,
		})
	}
	return out, nil
}

// Media returns the stored file of the given kind (MediaImage or MediaAudio) for an authorised actor.
func (s *Service) Media(db *gorm.DB, actor profiles.Actor, c *models.Capture, kind string) ([]byte, string, error) {
	if c.TenantID != actor.TenantID || c.MediaKind != kind || c.MediaKey == "" || c.MediaDeletedAt != nil || s.Blobs == nil {
		return nil, "", ErrNotFound
	}
	if !RawVisible(actor, c) {
		return nil, "", ErrForbidden
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	data, err := s.Blobs.Get(ctx, c.MediaKey)
	if err != nil {
		return nil, "", ErrNotFound
	}
	return data, c.MediaMIME, nil
}

func idString(id *uuid.UUID) string {
	if id == nil {
		return ""
	}
	return id.String()
}

// contractVisible reports whether the actor may open the contract: they need
// contracts.view and access to the contract's document under the document rules.
func contractVisible(db *gorm.DB, actor profiles.Actor, contractID uuid.UUID) bool {
	if actor.User == nil || !services.UserHasPermission(clean(db), actor.User, "contracts.view") {
		return false
	}
	var doc models.Document
	err := clean(db).Where("tenant_id = ? AND id = (SELECT document_id FROM contracts WHERE tenant_id = ? AND id = ? AND deleted_at IS NULL)",
		actor.TenantID, actor.TenantID, contractID).First(&doc).Error
	return err == nil && services.CanAccessDocument(clean(db), actor.User, &doc)
}
