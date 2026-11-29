package profiles

import (
	"strings"
	"time"

	"backend/models"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Allowed enum values.
var (
	SeniorityValues    = []string{"C_LEVEL", "VP", "DIRECTOR", "MANAGER", "STAFF"}
	BuyingRoleValues   = []string{"DECISION_MAKER", "INFLUENCER", "USER", "PROCUREMENT", "CHAMPION", "BLOCKER", "ECONOMIC_BUYER", "GATEKEEPER"} // last two are legacy values, still readable and writable
	PreferredChannels  = []string{"EMAIL", "PHONE", "WHATSAPP", "SMS", "IN_PERSON"}
	ConsentValues      = []string{"UNKNOWN", "GRANTED", "DECLINED", "WITHDRAWN"}
	RelationshipStages = []string{"LEAD", "PROSPECT", "CUSTOMER", "CHURNED"}
	SizeBands          = []string{"1-10", "11-50", "51-200", "201-500", "501-1000", "1000+"}
	InteractionKinds   = []string{"NOTE", "CALL", "MEETING", "EMAIL", "LEAD_FORM", "CARD_SCAN", "VOICE_NOTE", "JOB_CHANGE", "MERGE", "SYSTEM"}
	// kinds a user or capture flow may add directly; JOB_CHANGE, MERGE and SYSTEM are written by the service.
	manualInteractionKinds = []string{"NOTE", "CALL", "MEETING", "EMAIL", "LEAD_FORM", "CARD_SCAN", "VOICE_NOTE"}
)

func oneOf(v string, set []string) bool {
	for _, s := range set {
		if s == v {
			return true
		}
	}
	return false
}

func enumCheck(name string, set []string) func(string) error {
	return func(v string) error {
		if v == "" || oneOf(v, set) {
			return nil
		}
		return invalid("invalid %s %q", name, v)
	}
}

func emailCheck(v string) error {
	if v != "" && NormalizeEmail(v) == "" {
		return invalid("invalid email address")
	}
	return nil
}

func phoneCheck(v string) error {
	if v != "" && NormalizePhone(v) == "" {
		return invalid("invalid phone number")
	}
	return nil
}

type personField struct {
	ptr      func(*models.Contact) *string
	validate func(string) error
}

type companyField struct {
	ptr      func(*models.Account) *string
	validate func(string) error
}

// personFields lists every person field that carries provenance. The API field
// name "title" maps to the legacy job_title column.
var personFields = map[string]personField{
	"first_name":        {ptr: func(c *models.Contact) *string { return &c.FirstName }},
	"last_name":         {ptr: func(c *models.Contact) *string { return &c.LastName }},
	"title":             {ptr: func(c *models.Contact) *string { return &c.JobTitle }},
	"department":        {ptr: func(c *models.Contact) *string { return &c.Department }},
	"seniority":         {ptr: func(c *models.Contact) *string { return &c.Seniority }, validate: enumCheck("seniority", SeniorityValues)},
	"buying_role":       {ptr: func(c *models.Contact) *string { return &c.BuyingRole }, validate: enumCheck("buying role", BuyingRoleValues)},
	"email":             {ptr: func(c *models.Contact) *string { return &c.Email }, validate: emailCheck},
	"phone":             {ptr: func(c *models.Contact) *string { return &c.Phone }, validate: phoneCheck},
	"mobile":            {ptr: func(c *models.Contact) *string { return &c.Mobile }, validate: phoneCheck},
	"linkedin_url":      {ptr: func(c *models.Contact) *string { return &c.LinkedInURL }},
	"preferred_channel": {ptr: func(c *models.Contact) *string { return &c.PreferredChannel }, validate: enumCheck("preferred channel", PreferredChannels)},
	"consent_status":    {ptr: func(c *models.Contact) *string { return &c.ConsentStatus }, validate: enumCheck("consent status", ConsentValues)},
	"interests":         {ptr: func(c *models.Contact) *string { return &c.Interests }},
	"stated_needs":      {ptr: func(c *models.Contact) *string { return &c.StatedNeeds }},
	"commitments":       {ptr: func(c *models.Contact) *string { return &c.Commitments }},
	"notes":             {ptr: func(c *models.Contact) *string { return &c.Notes }},
}

var companyFields = map[string]companyField{
	"name":                {ptr: func(a *models.Account) *string { return &a.Name }},
	"legal_name":          {ptr: func(a *models.Account) *string { return &a.LegalName }},
	"domain":              {ptr: func(a *models.Account) *string { return &a.Domain }},
	"website":             {ptr: func(a *models.Account) *string { return &a.Website }},
	"industry":            {ptr: func(a *models.Account) *string { return &a.Industry }},
	"size_band":           {ptr: func(a *models.Account) *string { return &a.SizeBand }, validate: enumCheck("size band", SizeBands)},
	"lifecycle_stage":     {ptr: func(a *models.Account) *string { return &a.LifecycleStage }, validate: enumCheck("relationship stage", RelationshipStages)},
	"address":             {ptr: func(a *models.Account) *string { return &a.Address }},
	"district":            {ptr: func(a *models.Account) *string { return &a.District }},
	"province":            {ptr: func(a *models.Account) *string { return &a.Province }},
	"country":             {ptr: func(a *models.Account) *string { return &a.Country }},
	"phone":               {ptr: func(a *models.Account) *string { return &a.Phone }, validate: phoneCheck},
	"email":               {ptr: func(a *models.Account) *string { return &a.Email }, validate: emailCheck},
	"aliases":             {ptr: func(a *models.Account) *string { return &a.Aliases }},
	"sites":               {ptr: func(a *models.Account) *string { return &a.Sites }},
	"background_notes":    {ptr: func(a *models.Account) *string { return &a.BackgroundNotes }},
	"reputation_notes":    {ptr: func(a *models.Account) *string { return &a.ReputationNotes }},
	"notes":               {ptr: func(a *models.Account) *string { return &a.Notes }},
	"registration_number": {ptr: func(a *models.Account) *string { return &a.RegistrationNumber }},
	"tax_number":          {ptr: func(a *models.Account) *string { return &a.TaxNumber }},
}

// SourceInput says where a batch of values came from.
type SourceInput struct {
	Type       string  // FORM | CARD | VOICE | NOTE | RESEARCH | MANUAL | IMPORT
	Ref        string  // id of the capture or document that produced the value
	Status     string  // CONFIRMED | AI_SUGGESTED (default CONFIRMED)
	Confidence float64 // 0..1 (default 1 for CONFIRMED)
	// FillOnly applies a value only to an empty field; a differing value is
	// stored as a non-current alternative. Used when auto-linking to an existing record.
	FillOnly bool
	// StoreOnly records the value as a non-current alternative and never
	// applies it. Used for AI values the reviewer did not touch.
	StoreOnly bool
}

func (s SourceInput) normalised() (SourceInput, error) {
	if s.Type == "" {
		s.Type = SourceManual
	}
	if !validSources[s.Type] {
		return s, invalid("invalid source type %q", s.Type)
	}
	if s.Status == "" {
		s.Status = StatusConfirmed
	}
	if s.Status != StatusConfirmed && s.Status != StatusAISuggested {
		return s, invalid("invalid status %q", s.Status)
	}
	if s.Confidence == 0 && s.Status == StatusConfirmed {
		s.Confidence = 1
	}
	s.Confidence = ClampConfidence(s.Confidence)
	return s, nil
}

// FieldWriteResult tells the caller what happened to a value.
type FieldWriteResult struct {
	Field    string    `json:"field"`
	Applied  bool      `json:"applied"` // false when kept only as a suggestion or alternative
	SourceID uuid.UUID `json:"source_id"`
	Skipped  bool      `json:"skipped"` // true when nothing was stored
}

// SaveFieldValue records value for an entity field with provenance and applies it
// to the entity according to the precedence rules (see ShouldApply). It is the
// function CaptureIQ should use to save sourced values. It locks the entity row,
// so call it inside a transaction when saving several values together.
func SaveFieldValue(tx *gorm.DB, actor Actor, entityType string, entityID uuid.UUID, field, value string, src SourceInput) (*FieldWriteResult, error) {
	src, err := src.normalised()
	if err != nil {
		return nil, err
	}
	value = strings.TrimSpace(value)
	if ContainsMask(value) {
		return nil, invalid("masked values cannot be saved")
	}
	if src.Status == StatusAISuggested && value == "" {
		return &FieldWriteResult{Field: field, Skipped: true}, nil
	}

	var cur CurrentState
	var curText string
	var entityCreated time.Time
	var set func(string)
	var save func() error
	switch entityType {
	case EntityPerson:
		spec, ok := personFields[field]
		if !ok {
			return nil, invalid("unknown person field %q", field)
		}
		if spec.validate != nil {
			if err := spec.validate(value); err != nil {
				if src.Status == StatusAISuggested {
					return &FieldWriteResult{Field: field, Skipped: true}, nil // an unreviewed AI value must not block the save
				}
				return nil, err
			}
		}
		c, err := loadContact(tx, actor.TenantID, entityID, true)
		if err != nil {
			return nil, err
		}
		p := spec.ptr(c)
		cur = currentState(tx, actor.TenantID, entityType, entityID, field, *p)
		curText = *p
		entityCreated = c.CreatedAt
		set = func(v string) {
			if field == "email" || field == "phone" {
				v = strings.TrimSpace(v)
			}
			*p = v
			recomputeContact(c)
		}
		save = func() error { return clean(tx).Save(c).Error }
	case EntityCompany:
		spec, ok := companyFields[field]
		if !ok {
			return nil, invalid("unknown company field %q", field)
		}
		if spec.validate != nil {
			if err := spec.validate(value); err != nil {
				if src.Status == StatusAISuggested {
					return &FieldWriteResult{Field: field, Skipped: true}, nil
				}
				return nil, err
			}
		}
		if field == "name" && value == "" {
			return nil, invalid("company name cannot be empty")
		}
		a, err := loadAccount(tx, actor.TenantID, entityID, true)
		if err != nil {
			return nil, err
		}
		p := spec.ptr(a)
		cur = currentState(tx, actor.TenantID, entityType, entityID, field, *p)
		curText = *p
		entityCreated = a.CreatedAt
		set = func(v string) {
			if field == "domain" {
				v = CompanyDomain(v)
			}
			*p = v
			recomputeAccount(a)
		}
		save = func() error { return clean(tx).Save(a).Error }
	default:
		return nil, invalid("unknown entity type")
	}

	apply := ShouldApply(cur, Incoming{Status: src.Status, Confidence: src.Confidence})
	if src.StoreOnly {
		apply = false
	}
	if src.FillOnly && cur.HasValue {
		// fill-only never replaces a confirmed value or one a user cleared, but a
		// confirmed value from the user still beats an AI suggestion
		apply = apply && cur.Status == StatusAISuggested && src.Status == StatusConfirmed
	}

	// a newer AI need, commitment or note is added to an earlier AI one, not put in its place
	if apply && src.Status == StatusAISuggested && cur.HasValue && strings.TrimSpace(curText) != "" &&
		(field == "stated_needs" || field == "commitments" || field == "notes") {
		if !strings.Contains(strings.ToLower(curText), strings.ToLower(value)) {
			value = strings.TrimSpace(curText) + "\n" + value
		}
	}

	row := models.ProfileFieldValue{
		TenantBaseModel: models.TenantBaseModel{TenantID: actor.TenantID},
		EntityType:      entityType, EntityID: entityID, Field: field, Value: value,
		SourceType: src.Type, SourceRef: src.Ref, Status: src.Status, Confidence: src.Confidence,
		IsCurrent: apply,
	}
	if actor.UserID != uuid.Nil {
		u := actor.UserID
		row.AddedBy = &u
	}
	if apply {
		// the value being replaced predates provenance: keep it in the history as an import first
		if cur.Legacy && strings.TrimSpace(curText) != "" && curText != value {
			at := entityCreated
			if at.IsZero() {
				at = time.Now()
			}
			if _, err := recordProvenance(tx, actor, entityType, entityID, field, curText, SourceImport, "", at); err != nil {
				return nil, err
			}
		}
		if err := clearCurrent(tx, actor.TenantID, entityType, entityID, field); err != nil {
			return nil, err
		}
		set(value)
		if err := save(); err != nil {
			return nil, err
		}
	}
	if err := clean(tx).Create(&row).Error; err != nil {
		return nil, err
	}
	return &FieldWriteResult{Field: field, Applied: apply, SourceID: row.ID}, nil
}

func clearCurrent(tx *gorm.DB, tenantID, entityType string, entityID uuid.UUID, field string) error {
	return clean(tx).Model(&models.ProfileFieldValue{}).
		Where("tenant_id = ? AND entity_type = ? AND entity_id = ? AND field = ? AND is_current", tenantID, entityType, entityID, field).
		Update("is_current", false).Error
}

// columnDefaults are the values the database gives a new row. With no
// provenance row behind them they are placeholders, not confirmed data.
var columnDefaults = map[string]map[string]string{
	EntityPerson:  {"seniority": "STAFF", "buying_role": "USER", "consent_status": "UNKNOWN", "interests": "[]"},
	EntityCompany: {"lifecycle_stage": "LEAD", "aliases": "[]", "sites": "[]"},
}

// currentState reads the provenance of the value currently on the entity.
// A value without a provenance row (legacy data) counts as confirmed, unless it
// is the column default. A field a user deliberately cleared (a confirmed empty
// value) counts as confirmed too, so an AI value cannot refill it.
func currentState(tx *gorm.DB, tenantID, entityType string, entityID uuid.UUID, field, columnValue string) CurrentState {
	blank := strings.TrimSpace(columnValue) == "" || columnValue == "[]"
	var row models.ProfileFieldValue
	err := clean(tx).Where("tenant_id = ? AND entity_type = ? AND entity_id = ? AND field = ? AND is_current", tenantID, entityType, entityID, field).
		Order("created_at DESC").First(&row).Error
	if err != nil {
		if blank {
			return CurrentState{}
		}
		if def, ok := columnDefaults[entityType][field]; ok && columnValue == def {
			return CurrentState{}
		}
		return CurrentState{HasValue: true, Status: StatusConfirmed, Confidence: 1, Legacy: true}
	}
	if blank {
		if row.Status == StatusConfirmed && strings.TrimSpace(row.Value) == "" {
			return CurrentState{HasValue: true, Status: StatusConfirmed, Confidence: 1, Cleared: true}
		}
		return CurrentState{}
	}
	return CurrentState{HasValue: true, Status: row.Status, Confidence: row.Confidence}
}

// FieldInput is one value for SaveFieldValues.
type FieldInput struct {
	Field string
	Value string
}

// SaveFieldValues saves several values from the same source in the caller's transaction.
func SaveFieldValues(tx *gorm.DB, actor Actor, entityType string, entityID uuid.UUID, values []FieldInput, src SourceInput) ([]FieldWriteResult, error) {
	out := make([]FieldWriteResult, 0, len(values))
	for _, v := range values {
		r, err := SaveFieldValue(tx, actor, entityType, entityID, v.Field, v.Value, src)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, nil
}

// ConfirmFieldValue turns a stored AI suggestion into a confirmed, applied value.
func ConfirmFieldValue(db *gorm.DB, actor Actor, sourceID uuid.UUID) error {
	return inTx(db, actor.TenantID, "", func(tx *gorm.DB) error {
		var row models.ProfileFieldValue
		if err := lockForUpdate(clean(tx)).Where("tenant_id = ? AND id = ?", actor.TenantID, sourceID).First(&row).Error; err != nil {
			return ErrNotFound
		}
		if ContainsMask(row.Value) {
			return invalid("masked values cannot be saved")
		}
		switch row.EntityType {
		case EntityPerson:
			spec, ok := personFields[row.Field]
			if !ok {
				return invalid("unknown field")
			}
			c, err := loadContact(tx, actor.TenantID, row.EntityID, true)
			if err != nil {
				return err
			}
			*spec.ptr(c) = row.Value
			recomputeContact(c)
			if err := clean(tx).Save(c).Error; err != nil {
				return err
			}
		case EntityCompany:
			spec, ok := companyFields[row.Field]
			if !ok {
				return invalid("unknown field")
			}
			a, err := loadAccount(tx, actor.TenantID, row.EntityID, true)
			if err != nil {
				return err
			}
			v := row.Value
			if row.Field == "domain" {
				v = CompanyDomain(v)
			}
			*spec.ptr(a) = v
			recomputeAccount(a)
			if err := clean(tx).Save(a).Error; err != nil {
				return err
			}
		}
		if err := clearCurrent(tx, actor.TenantID, row.EntityType, row.EntityID, row.Field); err != nil {
			return err
		}
		u := actor.UserID
		if err := clean(tx).Model(&row).Updates(map[string]interface{}{
			"status": StatusConfirmed, "is_current": true, "added_by": &u, "updated_at": time.Now(),
		}).Error; err != nil {
			return err
		}
		return audit(tx, actor, "PROFILE_FIELD_CONFIRM", "profiles", row.EntityID, map[string]interface{}{"entity_type": row.EntityType, "field": row.Field})
	})
}

// CurrentIsAI reports whether the value now on a field came from an AI
// suggestion rather than from a person.
func CurrentIsAI(tx *gorm.DB, tenantID, entityType string, entityID uuid.UUID, field string) bool {
	var n int64
	clean(tx).Model(&models.ProfileFieldValue{}).
		Where("tenant_id = ? AND entity_type = ? AND entity_id = ? AND field = ? AND is_current AND status = ?", tenantID, entityType, entityID, field, StatusAISuggested).
		Count(&n)
	return n > 0
}

// recordProvenance stores a confirmed provenance row for a change made outside
// SaveFieldValue (a merge appending text, a parent company, a link title), so the
// value is not left looking like unattributed legacy data. It makes the row the
// current one for the field and returns its id.
func recordProvenance(tx *gorm.DB, actor Actor, entityType string, entityID uuid.UUID, field, value, sourceType, sourceRef string, at time.Time) (uuid.UUID, error) {
	if err := clearCurrent(tx, actor.TenantID, entityType, entityID, field); err != nil {
		return uuid.Nil, err
	}
	row := models.ProfileFieldValue{
		TenantBaseModel: models.TenantBaseModel{TenantID: actor.TenantID},
		EntityType:      entityType, EntityID: entityID, Field: field, Value: value,
		SourceType: sourceType, SourceRef: sourceRef, Status: StatusConfirmed, Confidence: 1, IsCurrent: true,
	}
	row.CreatedAt, row.UpdatedAt = at, at
	if actor.UserID != uuid.Nil {
		u := actor.UserID
		row.AddedBy = &u
	}
	if err := clean(tx).Create(&row).Error; err != nil {
		return uuid.Nil, err
	}
	return row.ID, nil
}
