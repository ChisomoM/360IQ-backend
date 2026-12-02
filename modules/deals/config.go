package deals

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"backend/models"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Stage kinds.
const (
	KindOpen = "OPEN"
	KindWon  = "WON"
	KindLost = "LOST"
)

// Gate fields: what a stage can require before a deal enters it.
const (
	FieldMainContact  = "main_contact"
	FieldValue        = "value"
	FieldNextStep     = "next_step"
	FieldExpectedDate = "expected_close_date"
	FieldCloseDate    = "close_date"
	FieldLossReason   = "loss_reason"
	FieldCompetitors  = "competitors"
)

// GateField is one field a stage can require.
type GateField struct {
	Code  string `json:"code"`
	Label string `json:"label"`
}

// GateFields lists the gate fields in the order the screen shows them.
var GateFields = []GateField{
	{FieldMainContact, "Main contact"},
	{FieldValue, "Value"},
	{FieldNextStep, "Next step and date"},
	{FieldExpectedDate, "Expected close date"},
	{FieldCloseDate, "Close date"},
	{FieldLossReason, "Loss reason"},
	{FieldCompetitors, "Competitors"},
}

// GateFieldLabel returns the label of a gate field.
func GateFieldLabel(code string) string {
	for _, f := range GateFields {
		if f.Code == code {
			return f.Label
		}
	}
	return code
}

func gateOrder(code string) int {
	for i, f := range GateFields {
		if f.Code == code {
			return i
		}
	}
	return len(GateFields)
}

// cleanGate checks and orders a list of gate fields.
func cleanGate(fields []string, kind string) ([]string, error) {
	seen := map[string]bool{}
	out := []string{}
	for _, f := range fields {
		f = strings.TrimSpace(f)
		if f == "" || seen[f] {
			continue
		}
		if gateOrder(f) == len(GateFields) {
			return nil, invalid("unknown gate field %q", f)
		}
		if f == FieldLossReason && kind != KindLost {
			return nil, invalid("only Lost can require a loss reason")
		}
		seen[f] = true
		out = append(out, f)
	}
	if kind == KindLost && !seen[FieldLossReason] {
		out = append(out, FieldLossReason) // Lost always needs a loss reason
	}
	sort.SliceStable(out, func(i, j int) bool { return gateOrder(out[i]) < gateOrder(out[j]) })
	return out, nil
}

func gateList(raw string) []string {
	out := []string{}
	_ = json.Unmarshal([]byte(raw), &out)
	if out == nil {
		out = []string{}
	}
	return out
}

func toJSON(v interface{}) string {
	b, _ := json.Marshal(v)
	return string(b)
}

type defaultStage struct {
	Key, Name, Kind string
	Gate            []string
	Probability     int
	ExpectedDays    int // 0: none
}

var defaultStages = []defaultStage{
	{"NEW_LEAD", "New lead", KindOpen, nil, 10, 14},
	{"QUALIFIED", "Qualified", KindOpen, []string{FieldMainContact}, 25, 21},
	{"PROPOSAL", "Proposal", KindOpen, []string{FieldValue, FieldNextStep}, 50, 21},
	{"NEGOTIATION", "Negotiation", KindOpen, []string{FieldValue, FieldExpectedDate}, 75, 30},
	{"WON", "Won", KindWon, []string{FieldValue, FieldCloseDate}, 100, 0},
	{"LOST", "Lost", KindLost, []string{FieldLossReason}, 0, 0},
}

var defaultLossReasons = []string{"Price", "Chose a competitor", "No budget", "No decision", "Timing", "Requirements not met", "Other"}

func advisory(tx *gorm.DB, tenantID, kind string) error {
	return tx.Exec("SELECT pg_advisory_xact_lock(hashtext(?), hashtext(?))", tenantID, "deals:"+kind).Error
}

// EnsureDefaults creates a tenant's settings, default stages and loss reasons
// the first time deals are used. It is idempotent and safe to call concurrently.
func EnsureDefaults(db *gorm.DB, tenantID string) error {
	var n int64
	if err := clean(db).Model(&models.DealSettings{}).Where("tenant_id = ?", tenantID).Count(&n).Error; err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	return clean(db).Transaction(func(tx *gorm.DB) error {
		if err := advisory(tx, tenantID, "config"); err != nil {
			return err
		}
		var again int64
		clean(tx).Model(&models.DealSettings{}).Where("tenant_id = ?", tenantID).Count(&again)
		if again > 0 {
			return nil
		}
		var stages int64
		clean(tx).Model(&models.DealStage{}).Where("tenant_id = ?", tenantID).Count(&stages)
		if stages == 0 {
			for i, s := range defaultStages {
				p := s.Probability
				gate, _ := cleanGate(s.Gate, s.Kind)
				row := models.DealStage{TenantBaseModel: models.TenantBaseModel{TenantID: tenantID}, Key: s.Key, Name: s.Name, Kind: s.Kind, Position: i, RequiredFields: toJSON(gate), Probability: &p}
				if s.ExpectedDays > 0 {
					d := s.ExpectedDays
					row.ExpectedDays = &d
				}
				if err := clean(tx).Create(&row).Error; err != nil {
					return err
				}
			}
		}
		var reasons int64
		clean(tx).Model(&models.DealLossReason{}).Where("tenant_id = ?", tenantID).Count(&reasons)
		if reasons == 0 {
			for i, l := range defaultLossReasons {
				if err := clean(tx).Create(&models.DealLossReason{TenantBaseModel: models.TenantBaseModel{TenantID: tenantID}, Label: l, Position: i}).Error; err != nil {
					return err
				}
			}
		}
		return clean(tx).Create(&models.DealSettings{TenantBaseModel: models.TenantBaseModel{TenantID: tenantID}, BaseCurrency: DefaultCurrency, NextNumber: 1001}).Error
	})
}

// nextReference hands out the next deal reference, DEAL-1001 and up. The
// counter row is locked by the update, so two creates never get the same number.
func nextReference(tx *gorm.DB, tenantID string) (string, error) {
	var n int64
	if err := clean(tx).Raw(`UPDATE deal_settings SET next_number = next_number + 1, updated_at = now()
		WHERE tenant_id = ? AND deleted_at IS NULL RETURNING next_number - 1`, tenantID).Scan(&n).Error; err != nil {
		return "", err
	}
	if n == 0 {
		return "", errors.New("deal settings missing")
	}
	return fmt.Sprintf("DEAL-%d", n), nil
}

// BaseCurrency returns the tenant's base currency.
func BaseCurrency(db *gorm.DB, tenantID string) string {
	var s models.DealSettings
	if clean(db).Where("tenant_id = ?", tenantID).First(&s).Error == nil && s.BaseCurrency != "" {
		return s.BaseCurrency
	}
	return DefaultCurrency
}

// LoadStages returns a tenant's stages in order: open stages, then Won, then Lost.
func LoadStages(db *gorm.DB, tenantID string) ([]models.DealStage, error) {
	var rows []models.DealStage
	if err := clean(db).Where("tenant_id = ?", tenantID).Find(&rows).Error; err != nil {
		return nil, err
	}
	sortStages(rows)
	return rows, nil
}

func kindRank(k string) int {
	switch k {
	case KindWon:
		return 1
	case KindLost:
		return 2
	}
	return 0
}

func sortStages(rows []models.DealStage) {
	sort.SliceStable(rows, func(i, j int) bool {
		if ri, rj := kindRank(rows[i].Kind), kindRank(rows[j].Kind); ri != rj {
			return ri < rj
		}
		return rows[i].Position < rows[j].Position
	})
}

func stageByID(stages []models.DealStage, id uuid.UUID) (*models.DealStage, bool) {
	for i := range stages {
		if stages[i].ID == id {
			return &stages[i], true
		}
	}
	return nil, false
}

// LoadRateBook returns every rate of a tenant, to convert at any day.
func LoadRateBook(db *gorm.DB, tenantID string) (RateBook, error) {
	var rows []models.CurrencyRate
	if err := clean(db).Where("tenant_id = ?", tenantID).Order("effective_date DESC, created_at DESC").Find(&rows).Error; err != nil {
		return RateBook{}, err
	}
	entries := map[string][]RateEntry{}
	for _, r := range rows {
		entries[r.Currency] = append(entries[r.Currency], RateEntry{Day: r.EffectiveDate, Rate: r.Rate})
	}
	return NewRateBook(BaseCurrency(db, tenantID), entries), nil
}

// usedCurrencies lists the currencies of a tenant's deals.
func usedCurrencies(db *gorm.DB, tenantID string) []string {
	var out []string
	clean(db).Model(&models.Deal{}).Where("tenant_id = ?", tenantID).Distinct().Pluck("currency", &out)
	return out
}

// conversionDay is the day a deal's value is converted at: its close date when it
// is closed, today otherwise.
func conversionDay(kind string, closeDate *time.Time, today time.Time) time.Time {
	if kind != KindOpen && closeDate != nil {
		return *closeDate
	}
	return today
}

// ---- configuration changes (deals.configure) ----

func requireConfigure(a Actor) error {
	if !a.Configure {
		return forbidden("only admins can change deal settings")
	}
	return nil
}

func cleanName(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > max {
		s = string(r[:max])
	}
	return s
}

func checkExpectedDays(d *int) error {
	if d != nil && (*d < 1 || *d > 3650) {
		return invalid("the expected days must be between 1 and 3650")
	}
	return nil
}

func checkProbability(p *int) error {
	if p != nil && (*p < 0 || *p > 100) {
		return invalid("the probability must be between 0 and 100")
	}
	return nil
}

func nameTaken(tx *gorm.DB, tenantID, name string, except uuid.UUID) bool {
	var n int64
	clean(tx).Model(&models.DealStage{}).Where("tenant_id = ? AND lower(name) = lower(?) AND id <> ?", tenantID, name, except).Count(&n)
	return n > 0
}

// StageInput adds or changes a stage.
type StageInput struct {
	Name           *string
	RequiredFields *[]string
	Probability    *int
	ExpectedDays   *int       // 0 clears it
	AfterStageID   *uuid.UUID // where a new stage goes; nil puts it last among open stages
}

// AddStage adds an open stage, by default after the last open stage.
func AddStage(db *gorm.DB, a Actor, in StageInput) (*models.DealStage, error) {
	if err := requireConfigure(a); err != nil {
		return nil, err
	}
	if err := EnsureDefaults(db, a.TenantID); err != nil {
		return nil, err
	}
	name := ""
	if in.Name != nil {
		name = cleanName(*in.Name, 60)
	}
	if name == "" {
		return nil, invalid("a stage name is required")
	}
	if err := checkProbability(in.Probability); err != nil {
		return nil, err
	}
	if in.ExpectedDays != nil && *in.ExpectedDays == 0 {
		in.ExpectedDays = nil
	}
	if err := checkExpectedDays(in.ExpectedDays); err != nil {
		return nil, err
	}
	gate := []string{}
	if in.RequiredFields != nil {
		var err error
		if gate, err = cleanGate(*in.RequiredFields, KindOpen); err != nil {
			return nil, err
		}
	}
	var row models.DealStage
	err := clean(db).Transaction(func(tx *gorm.DB) error {
		if err := advisory(tx, a.TenantID, "config"); err != nil {
			return err
		}
		if nameTaken(tx, a.TenantID, name, uuid.Nil) {
			return conflict("there is already a stage called %s", name)
		}
		stages, err := LoadStages(tx, a.TenantID)
		if err != nil {
			return err
		}
		open := []models.DealStage{}
		for _, s := range stages {
			if s.Kind == KindOpen {
				open = append(open, s)
			}
		}
		at := len(open)
		if in.AfterStageID != nil {
			found := false
			for i, s := range open {
				if s.ID == *in.AfterStageID {
					at, found = i+1, true
				}
			}
			if !found {
				return invalid("a new stage goes after an open stage")
			}
		}
		var count int64
		clean(tx).Unscoped().Model(&models.DealStage{}).Where("tenant_id = ? AND key LIKE 'CUSTOM_%'", a.TenantID).Count(&count)
		row = models.DealStage{TenantBaseModel: models.TenantBaseModel{TenantID: a.TenantID}, Key: fmt.Sprintf("CUSTOM_%d", count+1),
			Name: name, Kind: KindOpen, RequiredFields: toJSON(gate), Probability: in.Probability, ExpectedDays: in.ExpectedDays}
		if err := clean(tx).Create(&row).Error; err != nil {
			if isUniqueViolation(err) {
				return conflict("the stage could not be added, try again")
			}
			return err
		}
		order := make([]models.DealStage, 0, len(open)+1)
		order = append(order, open[:at]...)
		order = append(order, row)
		order = append(order, open[at:]...)
		return renumber(tx, order)
	})
	if err != nil {
		return nil, err
	}
	return &row, nil
}

func renumber(tx *gorm.DB, open []models.DealStage) error {
	for i, s := range open {
		if err := clean(tx).Model(&models.DealStage{}).Where("id = ?", s.ID).Update("position", i).Error; err != nil {
			return err
		}
	}
	// Won and Lost always come after every open stage
	if err := clean(tx).Model(&models.DealStage{}).Where("tenant_id = ? AND kind = ?", open[0].TenantID, KindWon).Update("position", len(open)).Error; err != nil {
		return err
	}
	return clean(tx).Model(&models.DealStage{}).Where("tenant_id = ? AND kind = ?", open[0].TenantID, KindLost).Update("position", len(open)+1).Error
}

// UpdateStage renames a stage or changes its gate or probability. Won and Lost
// keep their names.
func UpdateStage(db *gorm.DB, a Actor, id uuid.UUID, in StageInput) ([]string, error) {
	if err := requireConfigure(a); err != nil {
		return nil, err
	}
	changed := []string{}
	err := clean(db).Transaction(func(tx *gorm.DB) error {
		if err := advisory(tx, a.TenantID, "config"); err != nil {
			return err
		}
		var s models.DealStage
		if err := clean(tx).Where("tenant_id = ? AND id = ?", a.TenantID, id).First(&s).Error; err != nil {
			return ErrNotFound
		}
		upd := map[string]interface{}{}
		if in.Name != nil {
			name := cleanName(*in.Name, 60)
			if name == "" {
				return invalid("a stage name is required")
			}
			if s.Kind != KindOpen && name != s.Name {
				return invalid("Won and Lost keep their names")
			}
			if name != s.Name {
				if nameTaken(tx, a.TenantID, name, s.ID) {
					return conflict("there is already a stage called %s", name)
				}
				upd["name"], changed = name, append(changed, "name")
			}
		}
		if in.RequiredFields != nil {
			gate, err := cleanGate(*in.RequiredFields, s.Kind)
			if err != nil {
				return err
			}
			upd["required_fields"], changed = toJSON(gate), append(changed, "required_fields")
		}
		if in.Probability != nil {
			if err := checkProbability(in.Probability); err != nil {
				return err
			}
			upd["probability"], changed = *in.Probability, append(changed, "probability")
		}
		if in.ExpectedDays != nil {
			if s.Kind != KindOpen {
				return invalid("only open stages have expected days")
			}
			if *in.ExpectedDays == 0 {
				upd["expected_days"] = nil
			} else {
				if err := checkExpectedDays(in.ExpectedDays); err != nil {
					return err
				}
				upd["expected_days"] = *in.ExpectedDays
			}
			changed = append(changed, "expected_days")
		}
		if len(upd) == 0 {
			return nil
		}
		return clean(tx).Model(&models.DealStage{}).Where("id = ?", s.ID).Updates(upd).Error
	})
	return changed, err
}

// ReorderStages sets the order of the open stages. The list must name every
// open stage once.
func ReorderStages(db *gorm.DB, a Actor, ids []uuid.UUID) error {
	if err := requireConfigure(a); err != nil {
		return err
	}
	return clean(db).Transaction(func(tx *gorm.DB) error {
		if err := advisory(tx, a.TenantID, "config"); err != nil {
			return err
		}
		stages, err := LoadStages(tx, a.TenantID)
		if err != nil {
			return err
		}
		open := map[uuid.UUID]models.DealStage{}
		for _, s := range stages {
			if s.Kind == KindOpen {
				open[s.ID] = s
			}
		}
		if len(ids) != len(open) {
			return invalid("list every open stage once. Won and Lost stay at the end")
		}
		order := make([]models.DealStage, 0, len(ids))
		seen := map[uuid.UUID]bool{}
		for _, id := range ids {
			s, ok := open[id]
			if !ok || seen[id] {
				return invalid("list every open stage once. Won and Lost stay at the end")
			}
			seen[id] = true
			order = append(order, s)
		}
		return renumber(tx, order)
	})
}

// RemoveStage removes an open stage. When deals are in it, moveTo must name
// another open stage: every deal moves there as a system move (no gate), with a
// history row noting "Stage removed". It returns how many deals moved.
func RemoveStage(db *gorm.DB, a Actor, id uuid.UUID, moveTo *uuid.UUID) (int, error) {
	if err := requireConfigure(a); err != nil {
		return 0, err
	}
	moved := 0
	err := run(db, func(tx *gorm.DB) error {
		moved = 0
		if err := advisory(tx, a.TenantID, "config"); err != nil {
			return err
		}
		stages, err := LoadStages(tx, a.TenantID)
		if err != nil {
			return err
		}
		s, ok := stageByID(stages, id)
		if !ok {
			return ErrNotFound
		}
		if s.Kind != KindOpen {
			return invalid("Won and Lost cannot be removed")
		}
		open := []models.DealStage{}
		for _, st := range stages {
			if st.Kind == KindOpen && st.ID != s.ID {
				open = append(open, st)
			}
		}
		if len(open) == 0 {
			return invalid("keep at least one open stage")
		}
		var ids []uuid.UUID
		if err := clean(tx).Model(&models.Deal{}).Where("tenant_id = ? AND stage_id = ?", a.TenantID, s.ID).Order("id").Pluck("id", &ids).Error; err != nil {
			return err
		}
		if len(ids) > 0 {
			if moveTo == nil {
				return conflict("%d deals are in %s. Choose the stage to move them to", len(ids), s.Name)
			}
			target, ok := stageByID(stages, *moveTo)
			if !ok || target.Kind != KindOpen || target.ID == s.ID {
				return invalid("move the deals to another open stage")
			}
			book, err := LoadRateBook(tx, a.TenantID)
			if err != nil {
				return err
			}
			who := actorName(tx, a)
			for _, dealID := range ids {
				var d models.Deal
				if err := clean(tx).Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", dealID).First(&d).Error; err != nil {
					return err
				}
				now := Now()
				if err := clean(tx).Model(&models.Deal{}).Where("id = ?", d.ID).Updates(map[string]interface{}{"stage_id": target.ID, "stage_entered_at": now, "updated_at": now}).Error; err != nil {
					return err
				}
				h := historyRow(&d, s, target, a.UserID, now, false, "", nil, book)
				h.System, h.Note = true, "Stage removed"
				if err := clean(tx).Create(h).Error; err != nil {
					return err
				}
				if err := event(tx, a, &d, nil, "Moved to "+target.Name+" by the system: stage "+s.Name+" removed by "+who); err != nil {
					return err
				}
				if err := audit(tx, a, "DEAL_SYSTEM_MOVE", d.ID, map[string]interface{}{"change_id": h.ID.String(), "from_stage": s.ID.String(), "to_stage": target.ID.String(), "reason": "stage_removed"}); err != nil {
					return err
				}
				moved++
			}
		}
		if err := clean(tx).Delete(&models.DealStage{}, "id = ?", s.ID).Error; err != nil {
			return err
		}
		return renumber(tx, open)
	})
	return moved, err
}

// LossReasons returns a tenant's loss reasons in order; archived ones only when asked.
func LossReasons(db *gorm.DB, tenantID string, withArchived bool) ([]models.DealLossReason, error) {
	q := clean(db).Where("tenant_id = ?", tenantID)
	if !withArchived {
		q = q.Where("archived = false")
	}
	var rows []models.DealLossReason
	err := q.Order("position ASC, created_at ASC").Find(&rows).Error
	return rows, err
}

// AddLossReason adds a reason at the end of the list.
func AddLossReason(db *gorm.DB, a Actor, label string) (*models.DealLossReason, error) {
	if err := requireConfigure(a); err != nil {
		return nil, err
	}
	if err := EnsureDefaults(db, a.TenantID); err != nil {
		return nil, err
	}
	label = cleanName(label, 80)
	if label == "" {
		return nil, invalid("a reason is required")
	}
	var row models.DealLossReason
	err := clean(db).Transaction(func(tx *gorm.DB) error {
		if err := advisory(tx, a.TenantID, "config"); err != nil {
			return err
		}
		var n int64
		clean(tx).Model(&models.DealLossReason{}).Where("tenant_id = ? AND lower(label) = lower(?)", a.TenantID, label).Count(&n)
		if n > 0 {
			return conflict("that reason is already in the list")
		}
		var max struct{ P *int }
		clean(tx).Model(&models.DealLossReason{}).Select("MAX(position) AS p").Where("tenant_id = ?", a.TenantID).Scan(&max)
		pos := 0
		if max.P != nil {
			pos = *max.P + 1
		}
		row = models.DealLossReason{TenantBaseModel: models.TenantBaseModel{TenantID: a.TenantID}, Label: label, Position: pos}
		return clean(tx).Create(&row).Error
	})
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// UpdateLossReason renames or archives a reason. Deals keep the reason they have.
func UpdateLossReason(db *gorm.DB, a Actor, id uuid.UUID, label *string, archived *bool) error {
	if err := requireConfigure(a); err != nil {
		return err
	}
	upd := map[string]interface{}{}
	if label != nil {
		l := cleanName(*label, 80)
		if l == "" {
			return invalid("a reason is required")
		}
		var n int64
		clean(db).Model(&models.DealLossReason{}).Where("tenant_id = ? AND lower(label) = lower(?) AND id <> ?", a.TenantID, l, id).Count(&n)
		if n > 0 {
			return conflict("that reason is already in the list")
		}
		upd["label"] = l
	}
	if archived != nil {
		upd["archived"] = *archived
	}
	if len(upd) == 0 {
		return nil
	}
	res := clean(db).Model(&models.DealLossReason{}).Where("tenant_id = ? AND id = ?", a.TenantID, id).Updates(upd)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}

// RateInput is one hand-entered exchange rate.
type RateInput struct {
	Currency      string
	Rate          float64
	EffectiveDate time.Time
}

// SetRate adds a rate, or replaces the rate for the same currency and date.
func SetRate(db *gorm.DB, a Actor, in RateInput) (*models.CurrencyRate, error) {
	if err := requireConfigure(a); err != nil {
		return nil, err
	}
	if err := EnsureDefaults(db, a.TenantID); err != nil {
		return nil, err
	}
	cur, err := NormalizeCurrency(in.Currency)
	if err != nil {
		return nil, err
	}
	if cur == BaseCurrency(db, a.TenantID) {
		return nil, invalid("%s is the base currency: its rate is always 1", cur)
	}
	if math.IsNaN(in.Rate) || math.IsInf(in.Rate, 0) || in.Rate <= 0 || in.Rate > 1e9 {
		return nil, invalid("the rate must be more than 0")
	}
	if in.EffectiveDate.IsZero() {
		return nil, invalid("an effective date is required")
	}
	day := time.Date(in.EffectiveDate.Year(), in.EffectiveDate.Month(), in.EffectiveDate.Day(), 0, 0, 0, 0, time.UTC)
	row := models.CurrencyRate{TenantBaseModel: models.TenantBaseModel{TenantID: a.TenantID}, Currency: cur, Rate: in.Rate, EffectiveDate: day, SetBy: a.UserID}
	err = clean(db).Transaction(func(tx *gorm.DB) error {
		// one rate per currency and day: a new one replaces the old
		if err := clean(tx).Where("tenant_id = ? AND currency = ? AND effective_date = ?", a.TenantID, cur, day.Format("2006-01-02")).
			Delete(&models.CurrencyRate{}).Error; err != nil {
			return err
		}
		return clean(tx).Clauses(clause.Returning{}).Create(&row).Error
	})
	if err != nil {
		return nil, err
	}
	return &row, nil
}

// RemoveRate removes one rate.
func RemoveRate(db *gorm.DB, a Actor, id uuid.UUID) error {
	if err := requireConfigure(a); err != nil {
		return err
	}
	res := clean(db).Where("tenant_id = ? AND id = ?", a.TenantID, id).Delete(&models.CurrencyRate{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}
