package deals

import (
	"math"
	"sort"
	"strings"
	"time"

	"backend/models"
	"backend/modules/profiles"
	"backend/services"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Ref is an id and a name.
type Ref struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// StageRef is a stage as a deal shows it.
type StageRef struct {
	ID       string `json:"id"`
	Key      string `json:"key"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Position int    `json:"position"`
}

// LossReasonRef is a loss reason as a deal shows it.
type LossReasonRef struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// DealView is a deal in lists and the start of its detail.
type DealView struct {
	ID                string         `json:"id"`
	Reference         string         `json:"reference"`
	Title             string         `json:"title"`
	Company           Ref            `json:"company"`
	MainContact       *Ref           `json:"main_contact"`
	Owner             Ref            `json:"owner"`
	Stage             StageRef       `json:"stage"`
	Status            string         `json:"status"`
	Amount            *float64       `json:"amount"`
	Currency          string         `json:"currency"`
	AmountDisplay     string         `json:"amount_display"`
	ValueMasked       bool           `json:"value_masked"`
	BaseAmount        *float64       `json:"base_amount"`
	BaseAmountDisplay string         `json:"base_amount_display"`
	ExpectedCloseDate *string        `json:"expected_close_date"`
	CloseDate         *string        `json:"close_date"`
	NextStep          string         `json:"next_step"`
	NextStepDate      *string        `json:"next_step_date"`
	Competitors       []string       `json:"competitors"`
	LossReason        *LossReasonRef `json:"loss_reason"`
	LossNote          string         `json:"loss_note"`
	Source            string         `json:"source"`
	LeadSource        string         `json:"lead_source"`
	LeadCaptureID     *string        `json:"lead_capture_id"`
	ExternalRef       string         `json:"external_ref"`
	StageEnteredAt    time.Time      `json:"stage_entered_at"`
	DaysInStage       int            `json:"days_in_stage"`
	ExpectedDays      *int           `json:"expected_days"`
	Stuck             bool           `json:"stuck"`
	NextStepOverdue   bool           `json:"next_step_overdue"`
	AgeDays           int            `json:"age_days"`
	CreatedAt         time.Time      `json:"created_at"`
	UpdatedAt         time.Time      `json:"updated_at"`
}

// CommitteeMember is one person on the buying committee.
type CommitteeMember struct {
	ContactID string `json:"contact_id"`
	Name      string `json:"name"`
	JobTitle  string `json:"job_title"`
	Company   string `json:"company"`
	Email     string `json:"email"`
	Phone     string `json:"phone"`
	Role      string `json:"role"`
	IsMain    bool   `json:"is_main"`
}

// HistoryItem is one stage change.
type HistoryItem struct {
	ID             string    `json:"id"`
	FromStage      *Ref      `json:"from_stage"`
	ToStage        Ref       `json:"to_stage"`
	ToKind         string    `json:"to_kind"`
	MovedBy        string    `json:"moved_by"`
	MovedByID      string    `json:"moved_by_id"`
	MovedAt        time.Time `json:"moved_at"`
	DaysInStage    int       `json:"days_in_stage"`
	Override       bool      `json:"override"`
	OverrideReason string    `json:"override_reason"`
	MissingFields  []string  `json:"missing_fields"`
	AmountDisplay  string    `json:"amount_display"`
	System         bool      `json:"system"`
	Note           string    `json:"note"`
}

// MissingField is a gate field a deal does not meet.
type MissingField struct {
	Field string `json:"field"`
	Label string `json:"label"`
}

// StageGate says what a deal is missing for one stage.
type StageGate struct {
	StageID string         `json:"stage_id"`
	Name    string         `json:"name"`
	Kind    string         `json:"kind"`
	Missing []MissingField `json:"missing"`
}

// NextStage is the next stage and what the deal needs for it.
type NextStage struct {
	ID      string         `json:"id"`
	Name    string         `json:"name"`
	Missing []MissingField `json:"missing"`
}

// ContractRef is a contract linked to the deal.
type ContractRef struct {
	ID      string  `json:"id"`
	Title   string  `json:"title"`
	DealID  string  `json:"deal_id"` // the typed deal id, if any
	EndDate *string `json:"end_date"`
}

// Answer is a qualification answer.
type Answer struct {
	Key        string    `json:"key"`
	Value      string    `json:"value"`
	Source     string    `json:"source"`
	AnsweredAt time.Time `json:"answered_at"`
}

// Can says what the viewer may do with the deal.
type Can struct {
	Edit          bool `json:"edit"`
	Move          bool `json:"move"`
	OverrideGate  bool `json:"override_gate"`
	ViewValue     bool `json:"view_value"`
	AddContract   bool `json:"add_contract"`
	LinkContracts bool `json:"link_contracts"`
}

// DealDetail is a deal with everything its screen shows.
type DealDetail struct {
	DealView
	Committee     []CommitteeMember `json:"committee"`
	History       []HistoryItem     `json:"history"`
	Gates         []StageGate       `json:"gates"`
	NextStage     *NextStage        `json:"next_stage"`
	Contracts     []ContractRef     `json:"contracts"`
	Unlinked      []ContractRef     `json:"unlinked_contracts"`
	Qualification []Answer          `json:"qualification"`
	Can           Can               `json:"can"`
}

func dateStr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.Format("2006-01-02")
	return &s
}

func idStr(id *uuid.UUID) *string {
	if id == nil {
		return nil
	}
	s := id.String()
	return &s
}

func missingFields(codes []string) []MissingField {
	out := make([]MissingField, 0, len(codes))
	for _, c := range codes {
		out = append(out, MissingField{c, GateFieldLabel(c)})
	}
	return out
}

func statusOf(kind string) string { return strings.ToLower(kind) }

// viewCtx holds what views need besides the deal rows.
type viewCtx struct {
	a       Actor
	base    string
	book    RateBook
	stages  []models.DealStage
	now     time.Time
	company map[uuid.UUID]string
	users   map[uuid.UUID]string
	mains   map[uuid.UUID]Ref
	reasons map[uuid.UUID]string
}

func newViewCtx(db *gorm.DB, a Actor, rows []models.Deal) (*viewCtx, error) {
	vc := &viewCtx{a: a, base: BaseCurrency(db, a.TenantID), now: Now(), company: map[uuid.UUID]string{}, users: map[uuid.UUID]string{}, mains: map[uuid.UUID]Ref{}, reasons: map[uuid.UUID]string{}}
	var err error
	if vc.stages, err = LoadStages(db, a.TenantID); err != nil {
		return nil, err
	}
	if vc.book, err = LoadRateBook(db, a.TenantID); err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return vc, nil
	}
	accIDs, userIDs, dealIDs, reasonIDs := []uuid.UUID{}, []uuid.UUID{}, []uuid.UUID{}, []uuid.UUID{}
	for _, d := range rows {
		accIDs, userIDs, dealIDs = append(accIDs, d.AccountID), append(userIDs, d.OwnerID), append(dealIDs, d.ID)
		if d.LossReasonID != nil {
			reasonIDs = append(reasonIDs, *d.LossReasonID)
		}
	}
	var accs []models.Account
	clean(db).Unscoped().Select("id", "name").Where("tenant_id = ? AND id IN ?", a.TenantID, accIDs).Find(&accs)
	for _, x := range accs {
		vc.company[x.ID] = x.Name
	}
	vc.loadUsers(db, userIDs)
	var mains []struct {
		DealID    uuid.UUID
		ContactID uuid.UUID
		FirstName string
		LastName  string
	}
	clean(db).Raw(`SELECT dc.deal_id, dc.contact_id, c.first_name, c.last_name FROM deal_contacts dc JOIN contacts c ON c.id = dc.contact_id
		WHERE dc.tenant_id = ? AND dc.deal_id IN ? AND dc.is_main = true AND dc.deleted_at IS NULL`, a.TenantID, dealIDs).Scan(&mains)
	for _, m := range mains {
		vc.mains[m.DealID] = Ref{m.ContactID.String(), strings.TrimSpace(m.FirstName + " " + m.LastName)}
	}
	if len(reasonIDs) > 0 {
		var rs []models.DealLossReason
		clean(db).Unscoped().Where("tenant_id = ? AND id IN ?", a.TenantID, reasonIDs).Find(&rs)
		for _, r := range rs {
			vc.reasons[r.ID] = r.Label
		}
	}
	return vc, nil
}

func (vc *viewCtx) loadUsers(db *gorm.DB, ids []uuid.UUID) {
	need := []uuid.UUID{}
	for _, id := range ids {
		if _, ok := vc.users[id]; !ok && id != uuid.Nil {
			need = append(need, id)
		}
	}
	if len(need) == 0 {
		return
	}
	var us []models.User
	clean(db).Unscoped().Select("id", "first_name", "last_name", "email").Where("tenant_id = ? AND id IN ?", vc.a.TenantID, need).Find(&us)
	for _, u := range us {
		n := strings.TrimSpace(u.FirstName + " " + u.LastName)
		if n == "" {
			n = "A user"
		}
		vc.users[u.ID] = n
	}
}

func (vc *viewCtx) stage(id uuid.UUID) models.DealStage {
	if s, ok := stageByID(vc.stages, id); ok {
		return *s
	}
	return models.DealStage{Name: "Unknown stage", Kind: KindOpen}
}

// amount shows a value, and its base-currency value at the rate in effect on day.
func (vc *viewCtx) amount(currency string, minor *int64, day time.Time) (*float64, string, *float64, string, bool) {
	if minor == nil {
		return nil, "", nil, "", !vc.a.ViewValue
	}
	if !vc.a.ViewValue {
		return nil, currency + " " + MaskedAmount, nil, "", true
	}
	v := MajorOf(*minor)
	disp := FormatMinor(currency, *minor)
	if b, ok := vc.book.Convert(currency, *minor, day); ok {
		return &v, disp, &b, FormatMajor(vc.base, b), false
	}
	return &v, disp, nil, "", false
}

func (vc *viewCtx) view(d models.Deal) DealView {
	st := vc.stage(d.StageID)
	today := dayOf(vc.now)
	amt, disp, base, baseDisp, masked := vc.amount(d.Currency, d.AmountMinor, conversionDay(st.Kind, d.CloseDate, today))
	v := DealView{
		ID: d.ID.String(), Reference: d.Reference, Title: d.Title,
		Company: Ref{d.AccountID.String(), vc.company[d.AccountID]}, Owner: Ref{d.OwnerID.String(), vc.users[d.OwnerID]},
		Stage: StageRef{st.ID.String(), st.Key, st.Name, st.Kind, st.Position}, Status: statusOf(st.Kind),
		Amount: amt, Currency: d.Currency, AmountDisplay: disp, ValueMasked: masked, BaseAmount: base, BaseAmountDisplay: baseDisp,
		ExpectedCloseDate: dateStr(d.ExpectedCloseDate), CloseDate: dateStr(d.CloseDate), NextStep: d.NextStep, NextStepDate: dateStr(d.NextStepDate),
		Competitors: competitorList(d.Competitors), LossNote: d.LossNote, Source: d.Source, LeadSource: d.LeadSource, LeadCaptureID: idStr(d.LeadCaptureID),
		StageEnteredAt: d.StageEnteredAt, DaysInStage: daysBetween(d.StageEnteredAt, vc.now), CreatedAt: d.CreatedAt, UpdatedAt: d.UpdatedAt,
		ExternalRef: d.ExternalRef, ExpectedDays: st.ExpectedDays,
	}
	if st.Kind == KindOpen {
		v.NextStepOverdue = d.NextStepDate != nil && d.NextStepDate.Before(today)
		v.Stuck = st.ExpectedDays != nil && v.DaysInStage > *st.ExpectedDays
	}
	if m, ok := vc.mains[d.ID]; ok {
		mm := m
		v.MainContact = &mm
	}
	if d.LossReasonID != nil {
		v.LossReason = &LossReasonRef{d.LossReasonID.String(), vc.reasons[*d.LossReasonID]}
	}
	end := vc.now
	if st.Kind != KindOpen {
		end = d.StageEnteredAt
	}
	v.AgeDays = daysBetween(d.CreatedAt, end)
	return v
}

// ---- list ----

// Filter narrows the deal list and summary.
type Filter struct {
	Query      string
	StageIDs   []uuid.UUID
	Status     string // open | won | lost
	OwnerID    *uuid.UUID
	CompanyID  *uuid.UUID
	Currency   string
	MinValue   *float64
	MaxValue   *float64
	CloseFrom  *time.Time
	CloseTo    *time.Time
	NextStepTo *time.Time // next step on or before this day (FocusIQ, the Today list)
	Overdue    bool       // open deals whose next step date is before today
	Stuck      bool       // open deals longer in their stage than its expected days
	Sort       string
	Page       int
	PageSize   int
}

// Page is one page of deals.
type Page struct {
	Items    []DealView `json:"items"`
	Total    int64      `json:"total"`
	Page     int        `json:"page"`
	PageSize int        `json:"page_size"`
}

// baseExpr is the approximate value of deal d (joined to its stage s) in the base
// currency, or NULL: open deals at the rate in effect today, closed deals at the
// rate in effect on their close date. The base code and the day come from the
// server, never from the request.
func baseExpr(base string, today time.Time) string {
	if !ValidCurrency(base) {
		base = DefaultCurrency
	}
	return "(CASE WHEN d.amount_minor IS NULL THEN NULL WHEN d.currency = '" + base + "' THEN d.amount_minor / 100.0 " +
		"ELSE d.amount_minor / 100.0 * (SELECT r.rate FROM currency_rates r WHERE r.tenant_id = d.tenant_id AND r.currency = d.currency " +
		"AND r.deleted_at IS NULL AND r.effective_date <= (CASE WHEN s.kind <> 'OPEN' AND d.close_date IS NOT NULL THEN d.close_date ELSE DATE '" +
		today.Format("2006-01-02") + "' END) ORDER BY r.effective_date DESC, r.created_at DESC LIMIT 1) END)"
}

const closeExpr = "(CASE WHEN s.kind = 'OPEN' THEN d.expected_close_date ELSE d.close_date END)"

func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(s)
}

// filtered builds the scoped, filtered query on deals d joined to stages s and companies a.
func filtered(db *gorm.DB, a Actor, f Filter, base string, today time.Time) (*gorm.DB, error) {
	if !a.ViewValue && (f.MinValue != nil || f.MaxValue != nil) {
		return nil, forbidden("you cannot filter by value")
	}
	q := a.scoped(clean(db).Table("deals AS d"), "d").
		Joins("JOIN deal_stages s ON s.id = d.stage_id").
		Joins("JOIN accounts a ON a.id = d.account_id").
		Where("d.deleted_at IS NULL")
	if t := strings.TrimSpace(f.Query); t != "" {
		like := "%" + escapeLike(strings.ToLower(t)) + "%"
		q = q.Where("(lower(d.title) LIKE ? OR lower(d.reference) LIKE ? OR lower(a.name) LIKE ?)", like, like, like)
	}
	if len(f.StageIDs) > 0 {
		q = q.Where("d.stage_id IN ?", f.StageIDs)
	}
	switch strings.ToLower(f.Status) {
	case "":
	case "open", "won", "lost":
		q = q.Where("s.kind = ?", strings.ToUpper(f.Status))
	default:
		return nil, invalid("the status is open, won or lost")
	}
	if f.OwnerID != nil {
		q = q.Where("d.owner_id = ?", *f.OwnerID)
	}
	if f.CompanyID != nil {
		q = q.Where("d.account_id = ?", *f.CompanyID)
	}
	if f.Currency != "" {
		c, err := NormalizeCurrency(f.Currency)
		if err != nil {
			return nil, err
		}
		q = q.Where("d.currency = ?", c)
	}
	if f.MinValue != nil || f.MaxValue != nil {
		expr := baseExpr(base, today)
		if f.Currency != "" {
			expr = "(d.amount_minor / 100.0)"
		}
		if f.MinValue != nil {
			q = q.Where(expr+" >= ?", *f.MinValue)
		}
		if f.MaxValue != nil {
			q = q.Where(expr+" <= ?", *f.MaxValue)
		}
	}
	if f.CloseFrom != nil {
		q = q.Where(closeExpr+" >= ?", f.CloseFrom.Format("2006-01-02"))
	}
	if f.CloseTo != nil {
		q = q.Where(closeExpr+" <= ?", f.CloseTo.Format("2006-01-02"))
	}
	if f.NextStepTo != nil {
		q = q.Where("d.next_step_date <= ?", f.NextStepTo.Format("2006-01-02"))
	}
	if f.Overdue {
		q = q.Where("s.kind = 'OPEN' AND d.next_step_date < ?", today.Format("2006-01-02"))
	}
	if f.Stuck {
		// days in stage counted in Lusaka, as in the deal view
		q = q.Where("s.kind = 'OPEN' AND s.expected_days IS NOT NULL AND (?::date - (d.stage_entered_at AT TIME ZONE 'Africa/Lusaka')::date) > s.expected_days",
			today.Format("2006-01-02"))
	}
	return q, nil
}

func orderBy(sortKey string, base string, today time.Time, canValue bool) (string, error) {
	desc := strings.HasPrefix(sortKey, "-")
	key := strings.TrimPrefix(sortKey, "-")
	dir := " ASC"
	if desc {
		dir = " DESC"
	}
	switch key {
	case "", "updated":
		if sortKey == "" {
			dir = " DESC"
		}
		return "d.updated_at" + dir + ", d.id", nil
	case "close":
		return closeExpr + dir + " NULLS LAST, d.id", nil
	case "value":
		if !canValue {
			return "", forbidden("you cannot sort by value")
		}
		return baseExpr(base, today) + dir + " NULLS LAST, d.id", nil
	case "stage":
		return "(CASE s.kind WHEN 'OPEN' THEN 0 WHEN 'WON' THEN 1 ELSE 2 END)" + dir + ", s.position" + dir + ", d.updated_at DESC, d.id", nil
	case "age":
		// oldest first is ascending age
		if desc {
			return "d.created_at ASC, d.id", nil
		}
		return "d.created_at DESC, d.id", nil
	case "next_step":
		return "d.next_step_date" + dir + " NULLS LAST, d.id", nil
	}
	return "", invalid("unknown sort")
}

// List returns one page of the deals the actor may see.
func List(db *gorm.DB, a Actor, f Filter) (*Page, error) {
	if err := EnsureDefaults(db, a.TenantID); err != nil {
		return nil, err
	}
	base := BaseCurrency(db, a.TenantID)
	today := dayOf(Now())
	q, err := filtered(db, a, f, base, today)
	if err != nil {
		return nil, err
	}
	order, err := orderBy(strings.TrimSpace(f.Sort), base, today, a.ViewValue)
	if err != nil {
		return nil, err
	}
	page, size := f.Page, f.PageSize
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 50
	}
	if size > 200 {
		size = 200
	}
	var total int64
	if err := q.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return nil, err
	}
	var rows []models.Deal
	if err := q.Select("d.*").Order(order).Limit(size).Offset((page - 1) * size).Find(&rows).Error; err != nil {
		return nil, err
	}
	vc, err := newViewCtx(db, a, rows)
	if err != nil {
		return nil, err
	}
	out := &Page{Items: make([]DealView, 0, len(rows)), Total: total, Page: page, PageSize: size}
	for _, d := range rows {
		out.Items = append(out.Items, vc.view(d))
	}
	return out, nil
}

// ---- summary ----

// Total is a count and an approximate total in the base currency.
type Total struct {
	Count        int64    `json:"count"`
	Total        *float64 `json:"total"`
	TotalDisplay string   `json:"total_display"`
}

// StageTotal is a Total for one stage.
type StageTotal struct {
	StageID string `json:"stage_id"`
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	Total
}

// CurrencyTotal is the deals in one currency, in that currency.
type CurrencyTotal struct {
	Currency      string   `json:"currency"`
	Count         int64    `json:"count"`
	Amount        *float64 `json:"amount"`
	AmountDisplay string   `json:"amount_display"`
}

// Unconverted is deals left out of totals for want of a rate.
type Unconverted struct {
	Currency string `json:"currency"`
	Count    int64  `json:"count"`
}

// SummaryView is counts and approximate totals of the deals the actor may see.
type SummaryView struct {
	BaseCurrency      string          `json:"base_currency"`
	Approximate       bool            `json:"approximate"`
	RatesAsOf         string          `json:"rates_as_of"`         // open deals are converted at the rates of this day
	ClosedConvertedAt string          `json:"closed_converted_at"` // "close_date": won and lost deals at the rate on their close date
	RatesStale        bool            `json:"rates_stale"`
	StaleCurrencies   []string        `json:"stale_currencies"`
	ValueMasked       bool            `json:"value_masked"`
	Open              Total           `json:"open"`
	Won               Total           `json:"won"`
	Lost              Total           `json:"lost"`
	ByStage           []StageTotal    `json:"by_stage"`
	ByCurrency        []CurrencyTotal `json:"by_currency"`
	Unconverted       []Unconverted   `json:"unconverted"`
}

// Summary counts the deals the list would show and totals their values in the
// base currency. Totals are approximate: open deals use today's hand-entered
// rates, closed deals the rate on their close date.
func Summary(db *gorm.DB, a Actor, f Filter) (*SummaryView, error) {
	if err := EnsureDefaults(db, a.TenantID); err != nil {
		return nil, err
	}
	base := BaseCurrency(db, a.TenantID)
	today := dayOf(Now())
	book, err := LoadRateBook(db, a.TenantID)
	if err != nil {
		return nil, err
	}
	q, err := filtered(db, a, f, base, today)
	if err != nil {
		return nil, err
	}
	var rows []struct {
		StageID     uuid.UUID
		Kind        string
		Currency    string
		AmountMinor *int64
		CloseDate   *time.Time
	}
	if err := q.Select("d.stage_id, s.kind, d.currency, d.amount_minor, d.close_date").Limit(100000).Scan(&rows).Error; err != nil {
		return nil, err
	}
	stages, err := LoadStages(db, a.TenantID)
	if err != nil {
		return nil, err
	}
	stale := book.Stale(usedCurrencies(db, a.TenantID), today)
	sv := &SummaryView{BaseCurrency: base, Approximate: true, RatesAsOf: today.Format("2006-01-02"), ClosedConvertedAt: "close_date",
		RatesStale: len(stale) > 0, StaleCurrencies: stale, ValueMasked: !a.ViewValue,
		ByStage: []StageTotal{}, ByCurrency: []CurrencyTotal{}, Unconverted: []Unconverted{}}
	type acc struct {
		n   int64
		sum float64
	}
	byStage := map[uuid.UUID]*acc{}
	byKind := map[string]*acc{KindOpen: {}, KindWon: {}, KindLost: {}}
	type cur struct {
		n   int64
		sum int64
	}
	byCur := map[string]*cur{}
	missingRate := map[string]int64{}
	for _, r := range rows {
		if byStage[r.StageID] == nil {
			byStage[r.StageID] = &acc{}
		}
		if byKind[r.Kind] == nil {
			byKind[r.Kind] = &acc{}
		}
		if byCur[r.Currency] == nil {
			byCur[r.Currency] = &cur{}
		}
		byStage[r.StageID].n++
		byKind[r.Kind].n++
		byCur[r.Currency].n++
		if r.AmountMinor == nil {
			continue
		}
		byCur[r.Currency].sum += *r.AmountMinor
		v, ok := book.Convert(r.Currency, *r.AmountMinor, conversionDay(r.Kind, r.CloseDate, today))
		if !ok {
			missingRate[r.Currency]++
			continue
		}
		byStage[r.StageID].sum += v
		byKind[r.Kind].sum += v
	}
	total := func(x *acc) Total {
		t := Total{Count: x.n}
		if a.ViewValue {
			v := math.Round(x.sum*100) / 100
			t.Total, t.TotalDisplay = &v, FormatMajor(base, v)
		} else {
			t.TotalDisplay = base + " " + MaskedAmount
		}
		return t
	}
	sv.Open, sv.Won, sv.Lost = total(byKind[KindOpen]), total(byKind[KindWon]), total(byKind[KindLost])
	for _, s := range stages {
		x := byStage[s.ID]
		if x == nil {
			x = &acc{}
		}
		sv.ByStage = append(sv.ByStage, StageTotal{StageID: s.ID.String(), Name: s.Name, Kind: s.Kind, Total: total(x)})
	}
	for _, c := range Currencies {
		x := byCur[c]
		if x == nil {
			continue
		}
		ct := CurrencyTotal{Currency: c, Count: x.n}
		if a.ViewValue {
			v := MajorOf(x.sum)
			ct.Amount, ct.AmountDisplay = &v, FormatMinor(c, x.sum)
		} else {
			ct.AmountDisplay = c + " " + MaskedAmount
		}
		sv.ByCurrency = append(sv.ByCurrency, ct)
	}
	for _, c := range Currencies {
		if n := missingRate[c]; n > 0 {
			sv.Unconverted = append(sv.Unconverted, Unconverted{c, n})
		}
	}
	return sv, nil
}

// ---- detail ----

// History returns a deal's stage changes, oldest first, with the days spent in
// each stage (until the next change, or until today for the current stage).
func History(db *gorm.DB, a Actor, id uuid.UUID) ([]HistoryItem, error) {
	d, err := Load(db, a, id)
	if err != nil {
		return nil, err
	}
	vc, err := newViewCtx(db, a, nil)
	if err != nil {
		return nil, err
	}
	return vc.history(db, d)
}

func (vc *viewCtx) history(db *gorm.DB, d *models.Deal) ([]HistoryItem, error) {
	var rows []models.DealStageChange
	if err := clean(db).Where("tenant_id = ? AND deal_id = ?", d.TenantID, d.ID).Order("moved_at ASC, created_at ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	ids := []uuid.UUID{}
	for _, r := range rows {
		ids = append(ids, r.MovedBy)
	}
	vc.loadUsers(db, ids)
	out := make([]HistoryItem, 0, len(rows))
	for i, r := range rows {
		until := vc.now
		if i+1 < len(rows) {
			until = rows[i+1].MovedAt
		}
		h := HistoryItem{
			ID: r.ID.String(), ToStage: Ref{r.ToStageID.String(), r.ToStageName}, ToKind: r.ToStageKind,
			MovedBy: vc.users[r.MovedBy], MovedByID: r.MovedBy.String(), MovedAt: r.MovedAt, DaysInStage: daysBetween(r.MovedAt, until),
			Override: r.Override, OverrideReason: r.OverrideReason, MissingFields: gateList(r.MissingFields), System: r.System, Note: r.Note,
		}
		if r.FromStageID != nil {
			h.FromStage = &Ref{r.FromStageID.String(), r.FromStageName}
		}
		if r.AmountMinor != nil {
			_, h.AmountDisplay, _, _, _ = vc.amount(r.Currency, r.AmountMinor, dayOf(r.MovedAt))
		}
		out = append(out, h)
	}
	return out, nil
}

// Get returns a deal with its committee, history, gates and contracts.
func Get(db *gorm.DB, a Actor, id uuid.UUID) (*DealDetail, error) {
	d, err := Load(db, a, id)
	if err != nil {
		return nil, err
	}
	vc, err := newViewCtx(db, a, []models.Deal{*d})
	if err != nil {
		return nil, err
	}
	out := &DealDetail{DealView: vc.view(*d), Committee: []CommitteeMember{}, Gates: []StageGate{}, Contracts: []ContractRef{}, Unlinked: []ContractRef{}, Qualification: []Answer{}}
	canContracts := a.User != nil && services.UserHasPermission(clean(db), a.User, "contracts.manage")
	out.Can = Can{Edit: a.Manage, Move: a.Manage, OverrideGate: a.Manage && a.Override, ViewValue: a.ViewValue,
		AddContract: a.Manage && canContracts, LinkContracts: a.Manage && canContracts}

	var members []models.DealContact
	clean(db).Where("tenant_id = ? AND deal_id = ?", a.TenantID, d.ID).Order("is_main DESC, created_at ASC").Find(&members)
	main := false
	seen := map[uuid.UUID]bool{}
	for _, m := range members {
		if seen[m.ContactID] {
			continue // a merged person can appear twice
		}
		seen[m.ContactID] = true
		var c models.Contact
		if clean(db).Unscoped().Where("tenant_id = ? AND id = ?", a.TenantID, m.ContactID).First(&c).Error != nil {
			continue
		}
		company := ""
		if c.AccountID != nil {
			var acc models.Account
			if clean(db).Unscoped().Select("name").Where("id = ?", *c.AccountID).First(&acc).Error == nil {
				company = acc.Name
			}
		}
		phone := c.Phone
		if phone == "" {
			phone = c.Mobile
		}
		mask := a.Masked()
		out.Committee = append(out.Committee, CommitteeMember{
			ContactID: c.ID.String(), Name: strings.TrimSpace(c.FirstName + " " + c.LastName), JobTitle: c.JobTitle, Company: company,
			Email: profiles.MaskIf(mask, "email", c.Email), Phone: profiles.MaskIf(mask, "phone", phone), Role: m.Role, IsMain: m.IsMain,
		})
		if m.IsMain {
			main = true
		}
	}
	if out.History, err = vc.history(db, d); err != nil {
		return nil, err
	}
	cur := vc.stage(d.StageID)
	for _, s := range vc.stages {
		if s.ID == d.StageID {
			continue
		}
		probe := *d
		if s.Kind != KindLost {
			probe.LossReasonID = nil
		}
		if cur.Kind != KindOpen && s.Kind == KindOpen {
			probe.CloseDate = nil
		}
		if s.Kind != KindOpen && probe.CloseDate == nil && !contains(gateList(s.RequiredFields), FieldCloseDate) {
			t := dayOf(vc.now)
			probe.CloseDate = &t
		}
		out.Gates = append(out.Gates, StageGate{StageID: s.ID.String(), Name: s.Name, Kind: s.Kind, Missing: missingFields(missing(&probe, main, &s))})
	}
	if cur.Kind == KindOpen {
		if next := nextStage(vc.stages, cur); next != nil {
			for _, g := range out.Gates {
				if g.StageID == next.ID.String() {
					out.NextStage = &NextStage{ID: g.StageID, Name: g.Name, Missing: g.Missing}
				}
			}
		}
	}
	out.Contracts = contractsWhere(db, a, "deal_ref = ?", d.ID)
	out.Unlinked = contractsWhere(db, a, "deal_ref IS NULL AND account_id = ?", d.AccountID)
	var answers []models.DealAnswer
	clean(db).Where("tenant_id = ? AND deal_id = ?", a.TenantID, d.ID).Order("answered_at ASC").Find(&answers)
	for _, x := range answers {
		out.Qualification = append(out.Qualification, Answer{x.Key, x.Value, x.Source, x.AnsweredAt})
	}
	return out, nil
}

// nextStage is the open stage after cur, or Won after the last open stage.
func nextStage(stages []models.DealStage, cur models.DealStage) *models.DealStage {
	for i, s := range stages {
		if s.ID == cur.ID && i+1 < len(stages) {
			return &stages[i+1]
		}
	}
	return nil
}

// contractsWhere lists contracts matching where that the actor may open: they
// need contracts.view and access to each contract's document.
func contractsWhere(db *gorm.DB, a Actor, where string, arg interface{}) []ContractRef {
	out := []ContractRef{}
	if !clean(db).Migrator().HasColumn(&models.Contract{}, "deal_ref") || a.User == nil {
		return out
	}
	if !services.UserHasPermission(clean(db), a.User, "contracts.view") {
		return out
	}
	var list []models.Contract
	clean(db).Where("tenant_id = ?", a.TenantID).Where(where, arg).Order("created_at DESC").Limit(50).Find(&list)
	for _, c := range list {
		var doc models.Document
		if clean(db).Where("tenant_id = ? AND id = ?", a.TenantID, c.DocumentID).First(&doc).Error != nil {
			continue
		}
		if !services.CanAccessDocument(clean(db), a.User, &doc) {
			continue
		}
		out = append(out, ContractRef{ID: c.ID.String(), Title: c.Title, DealID: c.DealID, EndDate: dateStr(c.EndDate)})
	}
	return out
}

// Meta is what the deal screens need to know about the organisation's setup.
type Meta struct {
	Stages       []StageConfig      `json:"stages"`
	LossReasons  []LossReasonConfig `json:"loss_reasons"`
	Currencies   []string           `json:"currencies"`
	BaseCurrency string             `json:"base_currency"`
	GateFields   []GateField        `json:"gate_fields"`
	BuyingRoles  []string           `json:"buying_roles"`
	Sources      []string           `json:"sources"`
	Rates        []RateView         `json:"rates"`
	RatesStale   bool               `json:"rates_stale"`
	Stale        []string           `json:"stale_currencies"`
	Can          map[string]bool    `json:"can"`
}

// StageConfig is a stage with its gate.
type StageConfig struct {
	ID             string   `json:"id"`
	Key            string   `json:"key"`
	Name           string   `json:"name"`
	Kind           string   `json:"kind"`
	Position       int      `json:"position"`
	RequiredFields []string `json:"required_fields"`
	Probability    *int     `json:"probability"`
	ExpectedDays   *int     `json:"expected_days"`
	DealCount      int64    `json:"deal_count"`
}

// LossReasonConfig is a loss reason.
type LossReasonConfig struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Archived bool   `json:"archived"`
}

// RateView is one exchange rate.
type RateView struct {
	ID            string    `json:"id"`
	Currency      string    `json:"currency"`
	Rate          float64   `json:"rate"`
	EffectiveDate string    `json:"effective_date"`
	SetBy         string    `json:"set_by"`
	CreatedAt     time.Time `json:"created_at"`
	Current       bool      `json:"current"`
}

// GetMeta returns the stages, loss reasons, currencies and rates. Archived
// reasons and all past rates are included for admins (settings).
func GetMeta(db *gorm.DB, a Actor, settings bool) (*Meta, error) {
	if err := EnsureDefaults(db, a.TenantID); err != nil {
		return nil, err
	}
	stages, err := LoadStages(db, a.TenantID)
	if err != nil {
		return nil, err
	}
	var counts []struct {
		StageID uuid.UUID
		N       int64
	}
	clean(db).Model(&models.Deal{}).Select("stage_id, COUNT(*) AS n").Where("tenant_id = ?", a.TenantID).Group("stage_id").Scan(&counts)
	countOf := map[uuid.UUID]int64{}
	for _, c := range counts {
		countOf[c.StageID] = c.N
	}
	m := &Meta{Stages: []StageConfig{}, LossReasons: []LossReasonConfig{}, Currencies: Currencies, BaseCurrency: BaseCurrency(db, a.TenantID),
		GateFields: GateFields, BuyingRoles: profiles.BuyingRoleValues, Sources: sources, Rates: []RateView{},
		Can: map[string]bool{"view": true, "manage": a.Manage, "view_value": a.ViewValue, "override_gate": a.Override, "configure": a.Configure, "view_all": a.AllDeals}}
	for _, s := range stages {
		m.Stages = append(m.Stages, StageConfig{s.ID.String(), s.Key, s.Name, s.Kind, s.Position, gateList(s.RequiredFields), s.Probability, s.ExpectedDays, countOf[s.ID]})
	}
	reasons, err := LossReasons(db, a.TenantID, settings)
	if err != nil {
		return nil, err
	}
	for _, r := range reasons {
		m.LossReasons = append(m.LossReasons, LossReasonConfig{r.ID.String(), r.Label, r.Archived})
	}
	var rates []models.CurrencyRate
	q := clean(db).Where("tenant_id = ?", a.TenantID).Order("currency ASC, effective_date DESC, created_at DESC")
	if !settings {
		q = q.Limit(200)
	}
	q.Find(&rates)
	today := dayOf(Now())
	current := map[string]bool{}
	vc := &viewCtx{a: a, users: map[uuid.UUID]string{}}
	ids := []uuid.UUID{}
	for _, r := range rates {
		ids = append(ids, r.SetBy)
	}
	vc.loadUsers(db, ids)
	for _, r := range rates {
		rv := RateView{ID: r.ID.String(), Currency: r.Currency, Rate: r.Rate, EffectiveDate: r.EffectiveDate.Format("2006-01-02"), SetBy: vc.users[r.SetBy], CreatedAt: r.CreatedAt}
		if !r.EffectiveDate.After(today) && !current[r.Currency] {
			current[r.Currency], rv.Current = true, true
		}
		if settings || rv.Current {
			m.Rates = append(m.Rates, rv)
		}
	}
	sort.SliceStable(m.Rates, func(i, j int) bool { return m.Rates[i].Currency < m.Rates[j].Currency })
	if book, err := LoadRateBook(db, a.TenantID); err == nil {
		m.Stale = book.Stale(usedCurrencies(db, a.TenantID), today)
	}
	if m.Stale == nil {
		m.Stale = []string{}
	}
	m.RatesStale = len(m.Stale) > 0
	return m, nil
}
