package deals

import (
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"strings"
	"time"

	"backend/models"
	"backend/modules/profiles"
	"backend/services"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Where a deal was created from.
const (
	SourceCompany    = "COMPANY"
	SourceCapture    = "CAPTURE"
	SourceTrajectory = "TRAJECTORY"
	SourceBoard      = "BOARD"
	SourceManual     = "MANUAL"
)

var sources = []string{SourceCompany, SourceCapture, SourceTrajectory, SourceBoard, SourceManual}

// minOverrideReason is the shortest reason accepted for a gate override.
const minOverrideReason = 10

// Now is the clock; tests replace it.
var Now = func() time.Time { return time.Now().UTC() }

// run runs fn in a transaction and runs it again after a deadlock, which a
// profile merge running at the same moment can cause.
func run(db *gorm.DB, fn func(tx *gorm.DB) error) error {
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		if err = clean(db).Transaction(fn); !profiles.IsDeadlock(err) {
			return err
		}
		time.Sleep(time.Duration(20*(attempt+1)) * time.Millisecond)
	}
	return err
}

// ---- edits ----

// DateField is a date that can be set or cleared.
type DateField struct {
	Set   bool
	Value *time.Time
}

// Patch holds the deal fields an edit or a move changes. Nil or unset fields
// are left alone.
type Patch struct {
	Title         *string
	OwnerID       *uuid.UUID
	AmountSet     bool
	Amount        *float64 // nil with AmountSet clears the value
	Currency      *string
	Expected      DateField
	CloseDate     DateField
	NextStep      *string
	NextStepDate  DateField
	Competitors   *[]string
	LeadSource    *string
	ExternalRef   *string
	LossReasonSet bool
	LossReasonID  *uuid.UUID
	LossNote      *string
}

func (p Patch) empty() bool {
	return p.Title == nil && p.OwnerID == nil && !p.AmountSet && p.Currency == nil && !p.Expected.Set && !p.CloseDate.Set &&
		p.NextStep == nil && !p.NextStepDate.Set && p.Competitors == nil && p.LeadSource == nil && p.ExternalRef == nil && !p.LossReasonSet && p.LossNote == nil
}

func checkDate(t *time.Time) (*time.Time, error) {
	if t == nil {
		return nil, nil
	}
	if t.Year() < 2000 || t.Year() > 2100 {
		return nil, invalid("the date must be between 2000 and 2100")
	}
	d := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	return &d, nil
}

func competitorList(raw string) []string {
	out := []string{}
	_ = json.Unmarshal([]byte(raw), &out)
	if out == nil {
		out = []string{}
	}
	return out
}

func cleanCompetitors(in []string) ([]string, error) {
	out := []string{}
	seen := map[string]bool{}
	for _, c := range in {
		c = cleanName(c, 80)
		k := strings.ToLower(c)
		if c == "" || seen[k] {
			continue
		}
		if profiles.ContainsMask(c) {
			return nil, invalid("masked values cannot be saved")
		}
		seen[k] = true
		out = append(out, c)
	}
	if len(out) > 20 {
		return nil, invalid("at most 20 competitors")
	}
	return out, nil
}

func cleanText(s string, max int, what string) (string, error) {
	s = strings.TrimSpace(s)
	if len([]rune(s)) > max {
		return "", invalid("the %s is too long (at most %d characters)", what, max)
	}
	if profiles.ContainsMask(s) {
		return "", invalid("masked values cannot be saved")
	}
	return s, nil
}

func loadOwner(tx *gorm.DB, tenantID string, id uuid.UUID) (*models.User, error) {
	var u models.User
	if err := clean(tx).Where("tenant_id = ? AND id = ? AND is_active = true", tenantID, id).First(&u).Error; err != nil {
		return nil, invalid("the owner was not found among active users")
	}
	return &u, nil
}

// apply checks a patch and applies it to d in memory. targetKind is the kind of
// the stage the deal is in, or is moving to. It returns the changed columns.
func apply(tx *gorm.DB, a Actor, d *models.Deal, p Patch, targetKind string) (map[string]interface{}, error) {
	upd := map[string]interface{}{}
	if p.Title != nil {
		t := cleanName(*p.Title, 200)
		if t == "" {
			return nil, invalid("a title is required")
		}
		if profiles.ContainsMask(t) {
			return nil, invalid("masked values cannot be saved")
		}
		d.Title, upd["title"] = t, t
	}
	if p.OwnerID != nil && *p.OwnerID != d.OwnerID {
		u, err := loadOwner(tx, a.TenantID, *p.OwnerID)
		if err != nil {
			return nil, err
		}
		d.OwnerID, d.DepartmentID = u.ID, u.DepartmentID
		upd["owner_id"], upd["department_id"] = u.ID, u.DepartmentID
	}
	if p.AmountSet || p.Currency != nil {
		if !a.ViewValue {
			return nil, forbidden("you cannot change deal values")
		}
	}
	if p.AmountSet {
		if p.Amount == nil {
			d.AmountMinor = nil
		} else {
			m, err := ToMinor(*p.Amount)
			if err != nil {
				return nil, err
			}
			d.AmountMinor = &m
		}
		upd["amount_minor"] = d.AmountMinor
	}
	if p.Currency != nil {
		c, err := NormalizeCurrency(*p.Currency)
		if err != nil {
			return nil, err
		}
		d.Currency, upd["currency"] = c, c
	}
	if p.Expected.Set {
		v, err := checkDate(p.Expected.Value)
		if err != nil {
			return nil, err
		}
		d.ExpectedCloseDate, upd["expected_close_date"] = v, v
	}
	if p.CloseDate.Set {
		v, err := checkDate(p.CloseDate.Value)
		if err != nil {
			return nil, err
		}
		d.CloseDate, upd["close_date"] = v, v
	}
	if p.NextStep != nil {
		v, err := cleanText(*p.NextStep, 500, "next step")
		if err != nil {
			return nil, err
		}
		d.NextStep, upd["next_step"] = v, v
	}
	if p.NextStepDate.Set {
		v, err := checkDate(p.NextStepDate.Value)
		if err != nil {
			return nil, err
		}
		d.NextStepDate, upd["next_step_date"] = v, v
	}
	if p.Competitors != nil {
		list, err := cleanCompetitors(*p.Competitors)
		if err != nil {
			return nil, err
		}
		d.Competitors, upd["competitors"] = toJSON(list), toJSON(list)
	}
	if p.LeadSource != nil {
		v, err := cleanText(*p.LeadSource, 120, "lead source")
		if err != nil {
			return nil, err
		}
		d.LeadSource, upd["lead_source"] = v, v
	}
	if p.ExternalRef != nil {
		v, err := cleanExternalRef(*p.ExternalRef)
		if err != nil {
			return nil, err
		}
		if v != "" && v != d.ExternalRef {
			var n int64
			clean(tx).Model(&models.Deal{}).Where("tenant_id = ? AND id <> ? AND external_ref <> '' AND upper(regexp_replace(external_ref, '\\s', '', 'g')) = ?", a.TenantID, d.ID, squashRef(v)).Count(&n)
			if n > 0 {
				return nil, conflict("another deal already has the reference %s", v)
			}
		}
		d.ExternalRef, upd["external_ref"] = v, v
	}
	if p.LossReasonSet {
		if p.LossReasonID != nil {
			if targetKind != KindLost {
				return nil, invalid("a loss reason is kept only on lost deals")
			}
			if d.LossReasonID == nil || *d.LossReasonID != *p.LossReasonID {
				var n int64
				clean(tx).Model(&models.DealLossReason{}).Where("tenant_id = ? AND id = ? AND archived = false", a.TenantID, *p.LossReasonID).Count(&n)
				if n == 0 {
					return nil, invalid("choose a loss reason from the list")
				}
			}
		}
		d.LossReasonID, upd["loss_reason_id"] = p.LossReasonID, p.LossReasonID
	}
	if p.LossNote != nil {
		v, err := cleanText(*p.LossNote, 1000, "note on the loss")
		if err != nil {
			return nil, err
		}
		d.LossNote, upd["loss_note"] = v, v
	}
	return upd, nil
}

// cleanExternalRef checks an old CRM or spreadsheet id: the characters a typed
// contract deal id may hold, at most 64.
func cleanExternalRef(s string) (string, error) {
	s = strings.TrimSpace(s)
	if len(s) > 64 {
		return "", invalid("the external reference is too long (at most 64 characters)")
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./# ", r)) {
			return "", invalid("the external reference may only hold letters, digits and - _ . / #")
		}
	}
	return s, nil
}

func squashRef(s string) string { return strings.ToUpper(strings.Join(strings.Fields(s), "")) }

// missing lists the gate fields of stage that d does not meet.
func missing(d *models.Deal, hasMain bool, stage *models.DealStage) []string {
	out := []string{}
	for _, f := range gateList(stage.RequiredFields) {
		ok := true
		switch f {
		case FieldMainContact:
			ok = hasMain
		case FieldValue:
			ok = d.AmountMinor != nil && *d.AmountMinor > 0
		case FieldNextStep:
			ok = strings.TrimSpace(d.NextStep) != "" && d.NextStepDate != nil
		case FieldExpectedDate:
			ok = d.ExpectedCloseDate != nil
		case FieldCloseDate:
			ok = d.CloseDate != nil
		case FieldLossReason:
			ok = d.LossReasonID != nil
		case FieldCompetitors:
			ok = len(competitorList(d.Competitors)) > 0
		}
		if !ok {
			out = append(out, f)
		}
	}
	return out
}

func hasMain(tx *gorm.DB, tenantID string, dealID uuid.UUID) bool {
	var n int64
	clean(tx).Model(&models.DealContact{}).Where("tenant_id = ? AND deal_id = ? AND is_main = true", tenantID, dealID).Count(&n)
	return n > 0
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// lockDeal loads a deal the actor may see and locks it for the transaction.
func lockDeal(tx *gorm.DB, a Actor, id uuid.UUID) (*models.Deal, error) {
	var d models.Deal
	if err := a.scoped(clean(tx), "").Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).First(&d).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &d, nil
}

func requireManage(a Actor) error {
	if !a.Manage {
		return forbidden("you cannot change deals")
	}
	return nil
}

// actorName is the acting user's name, for timeline wording.
func actorName(tx *gorm.DB, a Actor) string {
	if a.User != nil {
		if n := strings.TrimSpace(a.User.FirstName + " " + a.User.LastName); n != "" {
			return n
		}
	}
	var u models.User
	if a.UserID != uuid.Nil && clean(tx).Unscoped().Select("first_name", "last_name").Where("id = ?", a.UserID).First(&u).Error == nil {
		if n := strings.TrimSpace(u.FirstName + " " + u.LastName); n != "" {
			return n
		}
	}
	return "the system"
}

// event writes a deal entry on the shared timeline. Summaries never hold amounts.
func event(tx *gorm.DB, a Actor, d *models.Deal, contactID *uuid.UUID, summary string) error {
	id := d.ID
	acc := d.AccountID
	_, err := profiles.AddEventTx(tx, a.Actor, profiles.InteractionInput{
		AccountID: &acc, ContactID: contactID, Kind: "SYSTEM", Summary: summary, SourceType: "DEAL", SourceRef: d.ID.String(), OccurredAt: Now(), DealID: &id,
	})
	return err
}

// ---- create ----

// CommitteeInput is one person on the buying committee.
type CommitteeInput struct {
	ContactID uuid.UUID
	Role      string
}

// CreateInput creates a deal. Title and a company (or a confirmed capture) are required.
type CreateInput struct {
	Title         string
	CompanyID     *uuid.UUID
	CaptureID     *uuid.UUID
	Source        string
	StageID       *uuid.UUID
	MainContactID *uuid.UUID
	Committee     []CommitteeInput
	Patch         Patch  // the other fields
	ClientKey     string // a retry with the same key returns the deal already created
	// AllowDuplicate creates a deal for a capture that already has an open deal
	AllowDuplicate bool
}

// DuplicateCaptureError is a create for a capture that already has an open deal.
type DuplicateCaptureError struct {
	DealID    uuid.UUID
	Reference string
}

func (e *DuplicateCaptureError) Error() string {
	return "this lead already has an open deal, " + e.Reference
}

var clientKeyRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func byClientKey(db *gorm.DB, a Actor, key string) *models.Deal {
	var d models.Deal
	if clean(db).Where("tenant_id = ? AND created_by = ? AND client_key = ?", a.TenantID, a.UserID, key).First(&d).Error != nil {
		return nil
	}
	return &d
}

// Create makes a deal in the first open stage, or in the given stage through its
// gate. existed is true when a deal with the same client key was already made:
// that deal is returned and nothing is created.
func Create(db *gorm.DB, a Actor, in CreateInput) (deal *models.Deal, existed bool, err error) {
	if err := requireManage(a); err != nil {
		return nil, false, err
	}
	key := strings.TrimSpace(in.ClientKey)
	if key != "" {
		if !clientKeyRe.MatchString(key) {
			return nil, false, invalid("invalid client key")
		}
		if d := byClientKey(db, a, key); d != nil {
			return d, true, nil
		}
	}
	if err := EnsureDefaults(db, a.TenantID); err != nil {
		return nil, false, err
	}
	source := strings.ToUpper(strings.TrimSpace(in.Source))
	if source == "" {
		source = SourceManual
	}
	if !contains(sources, source) {
		return nil, false, invalid("unknown source")
	}
	var d models.Deal
	err = run(db, func(tx *gorm.DB) error {
		d = models.Deal{TenantBaseModel: models.TenantBaseModel{TenantID: a.TenantID}, Currency: DefaultCurrency, Competitors: "[]", Source: source, CreatedBy: a.UserID, ClientKey: key}
		companyID, mainID := in.CompanyID, in.MainContactID
		var capture *models.Capture
		if in.CaptureID != nil {
			c, err := fromCapture(tx, a, *in.CaptureID, in.AllowDuplicate, &d)
			if err != nil {
				return err
			}
			capture = c
			if companyID == nil {
				companyID = c.AccountID
			}
			if mainID == nil {
				mainID = c.ContactID
			}
		}
		if companyID == nil {
			return invalid("choose the company the deal is with")
		}
		var acc models.Account
		if err := clean(tx).Clauses(clause.Locking{Strength: "SHARE"}).Where("tenant_id = ? AND id = ? AND merged_into_id IS NULL", a.TenantID, *companyID).First(&acc).Error; err != nil {
			return invalid("the company was not found")
		}
		d.AccountID = acc.ID
		stages, err := LoadStages(tx, a.TenantID)
		if err != nil {
			return err
		}
		var stage *models.DealStage
		if in.StageID != nil {
			s, ok := stageByID(stages, *in.StageID)
			if !ok {
				return invalid("the stage was not found")
			}
			stage = s
		} else {
			stage = &stages[0] // the first open stage
		}
		owner := a.UserID
		if in.Patch.OwnerID != nil {
			owner = *in.Patch.OwnerID
		}
		u, err := loadOwner(tx, a.TenantID, owner)
		if err != nil {
			return err
		}
		d.OwnerID, d.DepartmentID = u.ID, u.DepartmentID
		p := in.Patch
		p.OwnerID = nil
		p.Title = &in.Title
		if _, err := apply(tx, a, &d, p, stage.Kind); err != nil {
			return err
		}
		if stage.Kind != KindOpen && d.CloseDate == nil && !contains(gateList(stage.RequiredFields), FieldCloseDate) {
			today := dayOf(Now())
			d.CloseDate = &today
		}
		committee, err := checkCommittee(tx, a.TenantID, mainID, in.Committee)
		if err != nil {
			return err
		}
		if miss := missing(&d, mainID != nil, stage); len(miss) > 0 {
			return &GateError{StageID: stage.ID, StageName: stage.Name, Missing: miss}
		}
		ref, err := nextReference(tx, a.TenantID)
		if err != nil {
			return err
		}
		book, err := LoadRateBook(tx, a.TenantID)
		if err != nil {
			return err
		}
		now := Now()
		d.Reference, d.StageID, d.StageEnteredAt = ref, stage.ID, now
		if err := clean(tx).Create(&d).Error; err != nil {
			if isUniqueViolation(err) && key != "" {
				return errClientKeyTaken
			}
			return err
		}
		return recordCreated(tx, a, &d, stage, mainID, committee, capture, historyRow(&d, nil, stage, a.UserID, now, false, "", nil, book))
	})
	if errors.Is(err, errClientKeyTaken) {
		// the same create arrived twice at once: the other one made the deal
		if prev := byClientKey(db, a, key); prev != nil {
			return prev, true, nil
		}
	}
	if err != nil {
		return nil, false, err
	}
	return &d, false, nil
}

var errClientKeyTaken = errors.New("client key taken")

// fromCapture loads the captured lead a deal starts from and copies its source
// onto d. A lead that already has an open deal is refused unless allowDuplicate.
func fromCapture(tx *gorm.DB, a Actor, id uuid.UUID, allowDuplicate bool, d *models.Deal) (*models.Capture, error) {
	c, err := loadCapture(tx, a, id)
	if err != nil {
		return nil, err
	}
	if !allowDuplicate {
		var open models.Deal
		if clean(tx).Table("deals AS d").Select("d.id, d.reference").Joins("JOIN deal_stages s ON s.id = d.stage_id").
			Where("d.tenant_id = ? AND d.lead_capture_id = ? AND s.kind = ? AND d.deleted_at IS NULL", a.TenantID, c.ID, KindOpen).
			Order("d.created_at").First(&open).Error == nil {
			return nil, &DuplicateCaptureError{DealID: open.ID, Reference: open.Reference}
		}
	}
	d.Source, d.LeadCaptureID = SourceCapture, &c.ID
	d.LeadSource = c.EventName
	if d.LeadSource == "" {
		d.LeadSource = captureLabel(c.Method)
	}
	return c, nil
}

// recordCreated writes what follows a new deal, in its transaction: the
// committee, the first history row, the timeline entry, the capture's own
// entry, won-deal signals and links to contracts typed with its reference.
func recordCreated(tx *gorm.DB, a Actor, d *models.Deal, stage *models.DealStage, mainID *uuid.UUID, committee []models.DealContact, capture *models.Capture, first *models.DealStageChange) error {
	for _, m := range committee {
		m.TenantID, m.DealID, m.AddedBy = a.TenantID, d.ID, a.UserID
		if err := clean(tx).Create(&m).Error; err != nil {
			return err
		}
	}
	if err := clean(tx).Create(first).Error; err != nil {
		return err
	}
	if err := event(tx, a, d, mainID, "Deal "+d.Reference+" created in "+stage.Name+" by "+actorName(tx, a)+": "+d.Title); err != nil {
		return err
	}
	if capture != nil {
		// the capture's own timeline entry also belongs to the deal
		if err := clean(tx).Model(&models.ProfileInteraction{}).
			Where("tenant_id = ? AND source_ref = ? AND deal_id IS NULL", a.TenantID, capture.ID.String()).
			Update("deal_id", d.ID).Error; err != nil {
			return err
		}
	}
	if stage.Kind == KindWon {
		if err := syncSignals(tx, d, stage, mainID, a.UserID); err != nil {
			return err
		}
	}
	return linkTypedContracts(tx, d)
}

func captureLabel(method string) string {
	switch method {
	case "FORM":
		return "Lead form"
	case "CARD":
		return "Business card"
	case "VOICE":
		return "Voice debrief"
	case "NOTE":
		return "Quick note"
	}
	return "Captured lead"
}

// loadCapture loads a confirmed capture the actor may read: their own, or any
// with capture.review.
func loadCapture(tx *gorm.DB, a Actor, id uuid.UUID) (*models.Capture, error) {
	var c models.Capture
	if err := clean(tx).Where("tenant_id = ? AND id = ?", a.TenantID, id).First(&c).Error; err != nil {
		return nil, invalid("the captured lead was not found")
	}
	if c.CreatedBy != a.UserID && (a.User == nil || !services.UserHasPermission(clean(tx), a.User, "capture.review")) {
		return nil, invalid("the captured lead was not found")
	}
	if c.Status != "CONFIRMED" || c.AccountID == nil {
		return nil, invalid("confirm the lead with its company in the lead inbox first")
	}
	return &c, nil
}

func validRole(r string) bool { return contains(profiles.BuyingRoleValues, r) }

// checkCommittee checks the people of a new deal; the main contact is added if
// missing. Each person's role defaults to their own buying role.
func checkCommittee(tx *gorm.DB, tenantID string, mainID *uuid.UUID, list []CommitteeInput) ([]models.DealContact, error) {
	all := list
	if mainID != nil {
		found := false
		for _, m := range list {
			if m.ContactID == *mainID {
				found = true
			}
		}
		if !found {
			all = append([]CommitteeInput{{ContactID: *mainID}}, list...)
		}
	}
	if len(all) > 50 {
		return nil, invalid("at most 50 people on a buying committee")
	}
	out := []models.DealContact{}
	seen := map[uuid.UUID]bool{}
	for _, m := range all {
		if m.ContactID == uuid.Nil || seen[m.ContactID] {
			continue
		}
		seen[m.ContactID] = true
		var c models.Contact
		if err := clean(tx).Clauses(clause.Locking{Strength: "SHARE"}).Where("tenant_id = ? AND id = ? AND merged_into_id IS NULL", tenantID, m.ContactID).First(&c).Error; err != nil {
			return nil, invalid("a person was not found among your people")
		}
		role := strings.ToUpper(strings.TrimSpace(m.Role))
		if role == "" {
			role = c.BuyingRole
		}
		if !validRole(role) {
			if strings.TrimSpace(m.Role) != "" {
				return nil, invalid("unknown buying role")
			}
			role = "USER"
		}
		out = append(out, models.DealContact{ContactID: c.ID, Role: role, IsMain: mainID != nil && c.ID == *mainID})
	}
	return out, nil
}

// historyRow records a move, with the value converted at the rate of the close
// date (closed stages) or the move day (open stages).
func historyRow(d *models.Deal, from *models.DealStage, to *models.DealStage, by uuid.UUID, at time.Time, override bool, reason string, miss []string, book RateBook) *models.DealStageChange {
	if miss == nil {
		miss = []string{}
	}
	row := &models.DealStageChange{
		TenantBaseModel: models.TenantBaseModel{TenantID: d.TenantID},
		DealID:          d.ID, ToStageID: to.ID, ToStageName: to.Name, ToStageKind: to.Kind, MovedBy: by, MovedAt: at,
		AmountMinor: d.AmountMinor, Currency: d.Currency, Override: override, OverrideReason: reason, MissingFields: toJSON(miss),
	}
	if from != nil {
		id := from.ID
		row.FromStageID, row.FromStageName = &id, from.Name
	}
	if d.AmountMinor != nil {
		if rate, _, ok := book.On(d.Currency, conversionDay(to.Kind, d.CloseDate, dayOf(at))); ok {
			r := rate
			b := int64(math.Round(float64(*d.AmountMinor) * rate))
			row.Rate, row.BaseAmountMinor = &r, &b
		}
	}
	return row
}

// linkTypedContracts links contracts whose typed deal id is this deal's
// reference and whose company is this deal's company.
func linkTypedContracts(tx *gorm.DB, d *models.Deal) error {
	if !tx.Migrator().HasColumn(&models.Contract{}, "deal_ref") {
		return nil
	}
	refs := []string{squashRef(d.Reference)}
	if d.ExternalRef != "" {
		refs = append(refs, squashRef(d.ExternalRef))
	}
	return clean(tx).Exec(`UPDATE contracts SET deal_ref = ?, updated_at = now()
		WHERE tenant_id = ? AND deal_ref IS NULL AND deleted_at IS NULL AND account_id = ? AND deal_id <> ''
		AND upper(regexp_replace(deal_id, '\s', '', 'g')) IN ?`, d.ID, d.TenantID, d.AccountID, refs).Error
}

// ---- update ----

// Update edits a deal's fields. A field the current stage requires cannot be
// cleared once it is filled. It returns the changed column names.
func Update(db *gorm.DB, a Actor, id uuid.UUID, p Patch) ([]string, error) {
	if err := requireManage(a); err != nil {
		return nil, err
	}
	if p.empty() {
		return []string{}, nil
	}
	var changed []string
	err := run(db, func(tx *gorm.DB) error {
		d, err := lockDeal(tx, a, id)
		if err != nil {
			return err
		}
		stages, err := LoadStages(tx, a.TenantID)
		if err != nil {
			return err
		}
		stage, _ := stageByID(stages, d.StageID)
		if stage == nil {
			return errors.New("deal stage missing")
		}
		main := hasMain(tx, a.TenantID, d.ID)
		before := missing(d, main, stage)
		upd, err := apply(tx, a, d, p, stage.Kind)
		if err != nil {
			return err
		}
		if lost := newlyMissing(before, missing(d, main, stage)); len(lost) > 0 {
			return &GateError{StageID: stage.ID, StageName: stage.Name, Missing: lost}
		}
		changed = keys(upd)
		if len(upd) == 0 {
			return nil
		}
		upd["updated_at"] = Now()
		if err := clean(tx).Model(&models.Deal{}).Where("id = ?", d.ID).Updates(upd).Error; err != nil {
			if isUniqueViolation(err) {
				return conflict("another deal already has that external reference")
			}
			return err
		}
		if _, ok := upd["external_ref"]; ok {
			if err := linkTypedContracts(tx, d); err != nil {
				return err
			}
		}
		return syncSignals(tx, d, stage, mainContact(tx, a.TenantID, d.ID), a.UserID)
	})
	return changed, err
}

func newlyMissing(before, after []string) []string {
	out := []string{}
	for _, f := range after {
		if !contains(before, f) {
			out = append(out, f)
		}
	}
	return out
}

func keys(m map[string]interface{}) []string {
	out := make([]string, 0, len(m))
	for _, f := range []string{"title", "owner_id", "amount_minor", "currency", "expected_close_date", "close_date", "next_step", "next_step_date", "competitors", "lead_source", "external_ref", "loss_reason_id", "loss_note"} {
		if _, ok := m[f]; ok {
			out = append(out, f)
		}
	}
	return out
}

func mainContact(tx *gorm.DB, tenantID string, dealID uuid.UUID) *uuid.UUID {
	var m models.DealContact
	if clean(tx).Where("tenant_id = ? AND deal_id = ? AND is_main = true", tenantID, dealID).First(&m).Error != nil {
		return nil
	}
	return &m.ContactID
}

// ---- move ----

// MoveInput moves a deal to a stage. Patch fills fields in the same step.
type MoveInput struct {
	StageID uuid.UUID
	// FromStageID is the stage the screen showed the deal in. When it is set and
	// the deal is no longer there, nothing changes and a *StageChangedError is returned.
	FromStageID    *uuid.UUID
	Patch          Patch
	OverrideReason string
}

// StageChangedError is a move made from a stage the deal has already left.
type StageChangedError struct {
	DealID uuid.UUID
}

func (e *StageChangedError) Error() string {
	return "this deal was moved by someone else in the meantime"
}

// MoveResult says what the move did.
type MoveResult struct {
	ChangeID uuid.UUID
	From, To string
	Override bool
	Missing  []string
	Fields   []string
}

// Move moves a deal through the target stage's gate. The fields in the patch
// are saved with the move or not at all. A manager may move past a gate with
// a reason; the move then records the reason and what was missing.
func Move(db *gorm.DB, a Actor, id uuid.UUID, in MoveInput) (*MoveResult, error) {
	if err := requireManage(a); err != nil {
		return nil, err
	}
	reason := strings.TrimSpace(in.OverrideReason)
	var res MoveResult
	err := run(db, func(tx *gorm.DB) error {
		res = MoveResult{}
		d, err := lockDeal(tx, a, id)
		if err != nil {
			return err
		}
		stages, err := LoadStages(tx, a.TenantID)
		if err != nil {
			return err
		}
		from, _ := stageByID(stages, d.StageID)
		to, ok := stageByID(stages, in.StageID)
		if !ok {
			return invalid("the stage was not found")
		}
		if from == nil {
			return errors.New("deal stage missing")
		}
		if in.FromStageID != nil && *in.FromStageID != d.StageID {
			return &StageChangedError{DealID: d.ID}
		}
		if from.ID == to.ID {
			return conflict("the deal is already in %s", to.Name)
		}
		// a deal that is not lost keeps no loss reason; a deal that reopens loses its close date
		if to.Kind != KindLost {
			d.LossReasonID, d.LossNote = nil, ""
		}
		if from.Kind != KindOpen && to.Kind == KindOpen {
			d.CloseDate = nil
		}
		upd, err := apply(tx, a, d, in.Patch, to.Kind)
		if err != nil {
			return err
		}
		if to.Kind != KindOpen && d.CloseDate == nil && !contains(gateList(to.RequiredFields), FieldCloseDate) {
			today := dayOf(Now())
			d.CloseDate = &today
		}
		mainID := mainContact(tx, a.TenantID, d.ID)
		miss := missing(d, mainID != nil, to)
		override := false
		if len(miss) > 0 {
			locked := contains(miss, FieldLossReason)
			if reason == "" {
				return &GateError{StageID: to.ID, StageName: to.Name, Missing: miss, CanOverride: a.Override && !locked, Locked: locked}
			}
			if !a.Override {
				return forbidden("only a manager can move a deal past a gate")
			}
			if locked {
				return &GateError{StageID: to.ID, StageName: to.Name, Missing: miss, Locked: true}
			}
			if len([]rune(reason)) < minOverrideReason {
				return invalid("give a reason of at least %d characters for moving past the gate", minOverrideReason)
			}
			if len([]rune(reason)) > 1000 {
				return invalid("the reason is too long (at most 1000 characters)")
			}
			override = true
		} else {
			reason = ""
		}
		now := Now()
		res.Fields = keys(upd)
		cols := map[string]interface{}{
			"stage_id": to.ID, "stage_entered_at": now, "updated_at": now,
			"close_date": d.CloseDate, "loss_reason_id": d.LossReasonID, "loss_note": d.LossNote,
		}
		for k, v := range upd {
			cols[k] = v
		}
		if err := clean(tx).Model(&models.Deal{}).Where("id = ?", d.ID).Updates(cols).Error; err != nil {
			return err
		}
		d.StageID, d.StageEnteredAt = to.ID, now
		book, err := LoadRateBook(tx, a.TenantID)
		if err != nil {
			return err
		}
		h := historyRow(d, from, to, a.UserID, now, override, reason, miss, book)
		if !override {
			h.MissingFields = "[]"
		}
		if err := clean(tx).Create(h).Error; err != nil {
			return err
		}
		summary := "Moved to " + to.Name + " by " + actorName(tx, a)
		if to.Kind == KindLost {
			var lr models.DealLossReason
			clean(tx).Unscoped().Select("label").Where("id = ?", d.LossReasonID).First(&lr)
			summary += ": " + lr.Label
		}
		if override {
			summary += ", past the gate (reason recorded)"
		}
		if err := event(tx, a, d, nil, summary); err != nil {
			return err
		}
		if err := syncSignals(tx, d, to, mainID, a.UserID); err != nil {
			return err
		}
		if override {
			// audited here, in the move's transaction, so an override is never unrecorded
			if err := audit(tx, a, "DEAL_GATE_OVERRIDE", d.ID, map[string]interface{}{
				"change_id": h.ID.String(), "from_stage": from.ID.String(), "to_stage": to.ID.String(), "missing_fields": miss,
			}); err != nil {
				return err
			}
		}
		res = MoveResult{ChangeID: h.ID, From: from.Name, To: to.Name, Override: override, Missing: miss, Fields: res.Fields}
		if !override {
			res.Missing = []string{}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return &res, nil
}

// ---- delete ----

// ErrHasContract refuses to delete a Won deal that has a linked contract.
var ErrHasContract = errors.New("a won deal with a contract cannot be deleted")

// Delete removes a deal. Its history stays; its signals and contract links go,
// and its timeline entries are hidden. A Won deal with a contract stays.
func Delete(db *gorm.DB, a Actor, id uuid.UUID) error {
	if err := requireManage(a); err != nil {
		return err
	}
	return run(db, func(tx *gorm.DB) error {
		d, err := lockDeal(tx, a, id)
		if err != nil {
			return err
		}
		var kind string
		clean(tx).Model(&models.DealStage{}).Where("id = ?", d.StageID).Pluck("kind", &kind)
		if kind == KindWon && tx.Migrator().HasColumn(&models.Contract{}, "deal_ref") {
			var n int64
			clean(tx).Model(&models.Contract{}).Where("tenant_id = ? AND deal_ref = ?", a.TenantID, d.ID).Count(&n)
			if n > 0 {
				return ErrHasContract
			}
		}
		if err := clean(tx).Unscoped().Where("tenant_id = ? AND origin_kind = ? AND origin_id = ?", a.TenantID, models.SignalOriginDeal, d.ID).Delete(&models.LeadSignal{}).Error; err != nil {
			return err
		}
		if tx.Migrator().HasColumn(&models.Contract{}, "deal_ref") {
			if err := clean(tx).Model(&models.Contract{}).Where("tenant_id = ? AND deal_ref = ?", a.TenantID, d.ID).Update("deal_ref", nil).Error; err != nil {
				return err
			}
		}
		return clean(tx).Delete(&models.Deal{}, "id = ?", d.ID).Error
	})
}

// ---- buying committee ----

// ContactInput adds a person or changes their role or main flag.
type ContactInput struct {
	Role   *string
	IsMain *bool
}

func personName(tx *gorm.DB, tenantID string, id uuid.UUID) string {
	var c models.Contact
	clean(tx).Unscoped().Select("first_name", "last_name").Where("tenant_id = ? AND id = ?", tenantID, id).First(&c)
	n := strings.TrimSpace(c.FirstName + " " + c.LastName)
	if n == "" {
		n = "A person"
	}
	return n
}

// committeeWrite locks the deal and checks the main contact rule after fn.
func committeeWrite(db *gorm.DB, a Actor, id uuid.UUID, fn func(tx *gorm.DB, d *models.Deal) error) error {
	if err := requireManage(a); err != nil {
		return err
	}
	return run(db, func(tx *gorm.DB) error {
		d, err := lockDeal(tx, a, id)
		if err != nil {
			return err
		}
		stages, err := LoadStages(tx, a.TenantID)
		if err != nil {
			return err
		}
		stage, _ := stageByID(stages, d.StageID)
		before := hasMain(tx, a.TenantID, d.ID)
		if err := fn(tx, d); err != nil {
			return err
		}
		after := hasMain(tx, a.TenantID, d.ID)
		if stage != nil && before && !after && contains(gateList(stage.RequiredFields), FieldMainContact) {
			return &GateError{StageID: stage.ID, StageName: stage.Name, Missing: []string{FieldMainContact}}
		}
		if err := clean(tx).Model(&models.Deal{}).Where("id = ?", d.ID).Update("updated_at", Now()).Error; err != nil {
			return err
		}
		if stage != nil {
			return syncSignals(tx, d, stage, mainContact(tx, a.TenantID, d.ID), a.UserID)
		}
		return nil
	})
}

func setMain(tx *gorm.DB, d *models.Deal, contactID uuid.UUID) error {
	if err := clean(tx).Model(&models.DealContact{}).Where("tenant_id = ? AND deal_id = ? AND is_main = true AND contact_id <> ?", d.TenantID, d.ID, contactID).
		Update("is_main", false).Error; err != nil {
		return err
	}
	return clean(tx).Model(&models.DealContact{}).Where("tenant_id = ? AND deal_id = ? AND contact_id = ?", d.TenantID, d.ID, contactID).Update("is_main", true).Error
}

// AddContact puts a person on the buying committee.
func AddContact(db *gorm.DB, a Actor, id, contactID uuid.UUID, in ContactInput) error {
	return committeeWrite(db, a, id, func(tx *gorm.DB, d *models.Deal) error {
		var n int64
		clean(tx).Model(&models.DealContact{}).Where("tenant_id = ? AND deal_id = ? AND contact_id = ?", a.TenantID, d.ID, contactID).Count(&n)
		if n > 0 {
			return conflict("this person is already on the buying committee")
		}
		role := ""
		if in.Role != nil {
			role = *in.Role
		}
		list, err := checkCommittee(tx, a.TenantID, nil, []CommitteeInput{{ContactID: contactID, Role: role}})
		if err != nil {
			return err
		}
		var count int64
		clean(tx).Model(&models.DealContact{}).Where("tenant_id = ? AND deal_id = ?", a.TenantID, d.ID).Count(&count)
		if count >= 50 {
			return invalid("at most 50 people on a buying committee")
		}
		m := list[0]
		m.TenantID, m.DealID, m.AddedBy = a.TenantID, d.ID, a.UserID
		if err := clean(tx).Create(&m).Error; err != nil {
			return err
		}
		if in.IsMain != nil && *in.IsMain {
			if err := setMain(tx, d, contactID); err != nil {
				return err
			}
		}
		cid := contactID
		return event(tx, a, d, &cid, personName(tx, a.TenantID, contactID)+" added to the buying committee")
	})
}

// UpdateContact changes a member's role or makes them the main contact.
func UpdateContact(db *gorm.DB, a Actor, id, contactID uuid.UUID, in ContactInput) error {
	return committeeWrite(db, a, id, func(tx *gorm.DB, d *models.Deal) error {
		var m models.DealContact
		if err := clean(tx).Where("tenant_id = ? AND deal_id = ? AND contact_id = ?", a.TenantID, d.ID, contactID).First(&m).Error; err != nil {
			return ErrNotFound
		}
		if in.Role != nil {
			r := strings.ToUpper(strings.TrimSpace(*in.Role))
			if !validRole(r) {
				return invalid("unknown buying role")
			}
			// a person merged into another can appear twice: change every row
			if err := clean(tx).Model(&models.DealContact{}).Where("tenant_id = ? AND deal_id = ? AND contact_id = ?", a.TenantID, d.ID, contactID).Update("role", r).Error; err != nil {
				return err
			}
		}
		if in.IsMain != nil {
			if *in.IsMain {
				return setMain(tx, d, contactID)
			}
			return clean(tx).Model(&models.DealContact{}).Where("tenant_id = ? AND deal_id = ? AND contact_id = ?", a.TenantID, d.ID, contactID).Update("is_main", false).Error
		}
		return nil
	})
}

// RemoveContact takes a person off the buying committee.
func RemoveContact(db *gorm.DB, a Actor, id, contactID uuid.UUID) error {
	return committeeWrite(db, a, id, func(tx *gorm.DB, d *models.Deal) error {
		res := clean(tx).Where("tenant_id = ? AND deal_id = ? AND contact_id = ?", a.TenantID, d.ID, contactID).Delete(&models.DealContact{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrNotFound
		}
		cid := contactID
		return event(tx, a, d, &cid, personName(tx, a.TenantID, contactID)+" removed from the buying committee")
	})
}

// ---- notes ----

// NoteInput is a note, call, meeting or email on the deal's timeline.
type NoteInput struct {
	Kind       string
	Summary    string
	OccurredAt time.Time
	ContactID  *uuid.UUID
}

// AddNote adds an entry to the deal's timeline, which is also the company's.
func AddNote(db *gorm.DB, a Actor, id uuid.UUID, in NoteInput) (uuid.UUID, error) {
	if err := requireManage(a); err != nil {
		return uuid.Nil, err
	}
	d, err := Load(db, a, id)
	if err != nil {
		return uuid.Nil, err
	}
	kind := strings.ToUpper(strings.TrimSpace(in.Kind))
	if kind == "" {
		kind = "NOTE"
	}
	if !contains([]string{"NOTE", "CALL", "MEETING", "EMAIL"}, kind) {
		return uuid.Nil, invalid("choose note, call, meeting or email")
	}
	summary, err := cleanText(in.Summary, 4000, "note")
	if err != nil {
		return uuid.Nil, err
	}
	if summary == "" {
		return uuid.Nil, invalid("write the note first")
	}
	if !in.OccurredAt.IsZero() && in.OccurredAt.After(Now().Add(24*time.Hour)) {
		return uuid.Nil, invalid("the date cannot be in the future")
	}
	dealID := d.ID
	acc := d.AccountID
	row, err := profiles.AddInteraction(db, a.Actor, profiles.InteractionInput{
		ContactID: in.ContactID, AccountID: &acc, Kind: kind, Summary: summary, SourceType: "DEAL", SourceRef: d.ID.String(), OccurredAt: in.OccurredAt, DealID: &dealID,
	})
	if err != nil {
		if errors.Is(err, profiles.ErrInvalid) || errors.Is(err, profiles.ErrNotFound) {
			return uuid.Nil, invalid("%s", profiles.UserMessage(err))
		}
		return uuid.Nil, err
	}
	clean(db).Model(&models.Deal{}).Where("id = ?", d.ID).Update("updated_at", Now())
	return row.ID, nil
}

// Load returns a deal the actor may see.
func Load(db *gorm.DB, a Actor, id uuid.UUID) (*models.Deal, error) {
	var d models.Deal
	if err := a.scoped(clean(db), "").Where("id = ?", id).First(&d).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &d, nil
}
