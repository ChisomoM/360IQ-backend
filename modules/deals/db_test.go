package deals_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"backend/db"
	"backend/internal/testdb"
	"backend/models"
	"backend/modules/captures"
	"backend/modules/contracts"
	"backend/modules/deals"
	"backend/modules/deals/demo"
	"backend/modules/profiles"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

const tenant = "tenant-a"

type env struct {
	t       *testing.T
	db      *gorm.DB
	now     time.Time
	admin   deals.Actor // admin: everything
	rep     deals.Actor // user role in the sales department
	peer    deals.Actor // user role in the same department
	other   deals.Actor // user role in another department
	repUser models.User
	company models.Account
	person  models.Contact
	second  models.Contact
	stages  map[string]uuid.UUID
}

func newEnv(t *testing.T) *env {
	t.Helper()
	tdb := testdb.New(t)
	for _, m := range []func(*gorm.DB) error{func(d *gorm.DB) error { return profiles.Migrate(d, nil) }, captures.Migrate, contracts.Migrate, deals.Migrate} {
		if err := m(tdb); err != nil {
			t.Fatal(err)
		}
	}
	deals.Register()
	e := &env{t: t, db: tdb, now: time.Date(2026, 11, 2, 8, 0, 0, 0, time.UTC)}
	deals.Now = func() time.Time { return e.now }
	t.Cleanup(func() { deals.Now = func() time.Time { return time.Now().UTC() } })

	sales := models.Department{Name: "Sales", Code: "SAL"}
	sales.TenantID = tenant
	ops := models.Department{Name: "Operations", Code: "OPS"}
	ops.TenantID = tenant
	for _, d := range []*models.Department{&sales, &ops} {
		if err := tdb.Create(d).Error; err != nil {
			t.Fatal(err)
		}
	}
	a := testdb.User(t, tdb, tenant, "admin")
	r := testdb.User(t, tdb, tenant, "user")
	p := testdb.User(t, tdb, tenant, "user")
	o := testdb.User(t, tdb, tenant, "user")
	for u, dept := range map[*models.User]uuid.UUID{&r: sales.ID, &p: sales.ID, &o: ops.ID} {
		d := dept
		u.DepartmentID = &d
		tdb.Model(&models.User{}).Where("id = ?", u.ID).Update("department_id", d)
	}
	for _, f := range []func(*gorm.DB, string) error{db.EnsureProfilePermissions, db.EnsureContractPermissions, db.EnsureDealPermissions} {
		if err := f(tdb, tenant); err != nil {
			t.Fatal(err)
		}
	}
	actor := func(u models.User, sensitive bool) deals.Actor {
		uu := u
		return deals.ActorFor(tdb, profiles.Actor{UserID: u.ID, TenantID: tenant, User: &uu, CanSeeSensitive: sensitive})
	}
	e.admin, e.rep, e.peer, e.other, e.repUser = actor(a, true), actor(r, false), actor(p, false), actor(o, false), r

	e.company = models.Account{Name: "Mukuba Copper Ltd"}
	e.company.TenantID = tenant
	tdb.Create(&e.company)
	e.person = models.Contact{FirstName: "Bwalya", LastName: "Mwansa", Email: "bwalya@mukuba.example.com", BuyingRole: "DECISION_MAKER", AccountID: &e.company.ID}
	e.person.TenantID = tenant
	tdb.Create(&e.person)
	e.second = models.Contact{FirstName: "Chanda", LastName: "Example", BuyingRole: "INFLUENCER", AccountID: &e.company.ID}
	e.second.TenantID = tenant
	tdb.Create(&e.second)

	if err := deals.EnsureDefaults(tdb, tenant); err != nil {
		t.Fatal(err)
	}
	stages, _ := deals.LoadStages(tdb, tenant)
	e.stages = map[string]uuid.UUID{}
	for _, s := range stages {
		e.stages[s.Key] = s.ID
	}
	return e
}

func (e *env) create(a deals.Actor, in deals.CreateInput) *models.Deal {
	e.t.Helper()
	if in.CompanyID == nil && in.CaptureID == nil {
		in.CompanyID = &e.company.ID
	}
	if in.Title == "" {
		in.Title = "Site safety equipment"
	}
	d, _, err := deals.Create(e.db, a, in)
	if err != nil {
		e.t.Fatalf("create: %v", err)
	}
	return d
}

func f64(v float64) *float64 { return &v }
func str(s string) *string   { return &s }
func day(s string) *time.Time {
	t, _ := time.Parse("2006-01-02", s)
	return &t
}

func gateOf(t *testing.T, err error) *deals.GateError {
	t.Helper()
	var g *deals.GateError
	if !errors.As(err, &g) {
		t.Fatalf("want a gate error, got %v", err)
	}
	return g
}

func TestDefaultStagesAndConfiguration(t *testing.T) {
	e := newEnv(t)
	stages, _ := deals.LoadStages(e.db, tenant)
	names := []string{}
	for _, s := range stages {
		names = append(names, s.Name)
	}
	if strings.Join(names, ",") != "New lead,Qualified,Proposal,Negotiation,Won,Lost" {
		t.Fatalf("default stages: %v", names)
	}
	if _, err := deals.AddStage(e.db, e.rep, deals.StageInput{Name: str("Tender")}); !errors.Is(err, deals.ErrForbidden) {
		t.Errorf("only admins configure stages: %v", err)
	}
	q := e.stages["QUALIFIED"]
	tender, err := deals.AddStage(e.db, e.admin, deals.StageInput{Name: str("Tender"), AfterStageID: &q, RequiredFields: &[]string{"value", "competitors"}})
	if err != nil {
		t.Fatal(err)
	}
	stages, _ = deals.LoadStages(e.db, tenant)
	if stages[2].ID != tender.ID || stages[len(stages)-2].Kind != deals.KindWon || stages[len(stages)-1].Kind != deals.KindLost {
		t.Errorf("Tender goes after Qualified, Won and Lost stay last: %v", stages)
	}
	if _, err := deals.UpdateStage(e.db, e.admin, tender.ID, deals.StageInput{Name: str("Tender or RFP")}); err != nil {
		t.Fatal(err)
	}
	if _, err := deals.UpdateStage(e.db, e.admin, e.stages["WON"], deals.StageInput{Name: str("Closed")}); !errors.Is(err, deals.ErrInvalid) {
		t.Errorf("Won keeps its name: %v", err)
	}
	if _, err := deals.UpdateStage(e.db, e.admin, e.stages["LOST"], deals.StageInput{RequiredFields: &[]string{}}); err != nil {
		t.Fatal(err)
	}
	lost := mustStage(t, e.db, e.stages["LOST"])
	if !strings.Contains(lost.RequiredFields, "loss_reason") {
		t.Error("Lost always requires a loss reason")
	}
	// reorder: Tender first
	order := []uuid.UUID{tender.ID, e.stages["NEW_LEAD"], e.stages["QUALIFIED"], e.stages["PROPOSAL"], e.stages["NEGOTIATION"]}
	if err := deals.ReorderStages(e.db, e.admin, order); err != nil {
		t.Fatal(err)
	}
	if err := deals.ReorderStages(e.db, e.admin, append(order, e.stages["WON"])); !errors.Is(err, deals.ErrInvalid) {
		t.Errorf("Won cannot be reordered: %v", err)
	}
	stages, _ = deals.LoadStages(e.db, tenant)
	if stages[0].Name != "Tender or RFP" {
		t.Errorf("reordered: %v", stages[0].Name)
	}
	// a stage with deals cannot be removed; an empty one can
	e.create(e.admin, deals.CreateInput{StageID: &order[1]})
	if _, err := deals.RemoveStage(e.db, e.admin, order[1], nil); !errors.Is(err, deals.ErrConflict) {
		t.Errorf("a stage with deals needs a target: %v", err)
	}
	if _, err := deals.RemoveStage(e.db, e.admin, tender.ID, nil); err != nil {
		t.Errorf("an empty stage can be removed: %v", err)
	}
	if _, err := deals.RemoveStage(e.db, e.admin, e.stages["LOST"], nil); !errors.Is(err, deals.ErrInvalid) {
		t.Errorf("Lost cannot be removed: %v", err)
	}
}

func mustStage(t *testing.T, tdb *gorm.DB, id uuid.UUID) models.DealStage {
	var s models.DealStage
	if err := tdb.First(&s, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	return s
}

func TestGatesBlockWithMissingFieldsAndFillInPlace(t *testing.T) {
	e := newEnv(t)
	d := e.create(e.rep, deals.CreateInput{Source: deals.SourceCompany})
	if !strings.HasPrefix(d.Reference, "DEAL-10") {
		t.Errorf("reference: %s", d.Reference)
	}
	_, err := deals.Move(e.db, e.rep, d.ID, deals.MoveInput{StageID: e.stages["PROPOSAL"]})
	g := gateOf(t, err)
	if strings.Join(g.Missing, ",") != "value,next_step" || g.CanOverride {
		t.Errorf("missing: %+v", g)
	}
	if g.Error() != "Proposal needs: Value, Next step and date." {
		t.Errorf("message: %s", g.Error())
	}
	// nothing was saved by the refused move
	if got, _ := deals.Load(e.db, e.rep, d.ID); got.StageID != e.stages["NEW_LEAD"] {
		t.Error("a refused move changes nothing")
	}
	// fill the missing fields in place and move in one call
	e.now = e.now.Add(72 * time.Hour)
	res, err := deals.Move(e.db, e.rep, d.ID, deals.MoveInput{StageID: e.stages["PROPOSAL"], Patch: deals.Patch{
		AmountSet: true, Amount: f64(1200000), NextStep: str("Send the quote"), NextStepDate: deals.DateField{Set: true, Value: day("2026-11-10")},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Override || len(res.Fields) != 3 {
		t.Errorf("move result: %+v", res)
	}
	// a field the current stage needs cannot be cleared
	_, err = deals.Update(e.db, e.rep, d.ID, deals.Patch{AmountSet: true})
	if g := gateOf(t, err); strings.Join(g.Missing, ",") != "value" {
		t.Errorf("clearing the value: %+v", g)
	}
	// creating straight into a stage goes through its gate
	neg := e.stages["NEGOTIATION"]
	_, _, err = deals.Create(e.db, e.rep, deals.CreateInput{Title: "Board deal", CompanyID: &e.company.ID, StageID: &neg, Source: deals.SourceBoard})
	if g := gateOf(t, err); strings.Join(g.Missing, ",") != "value,expected_close_date" {
		t.Errorf("create into Negotiation: %+v", g)
	}
	// the gate for Qualified needs a main contact; making one main fills it
	if _, err := deals.Move(e.db, e.rep, d.ID, deals.MoveInput{StageID: e.stages["QUALIFIED"]}); gateOf(t, err).Missing[0] != "main_contact" {
		t.Error("Qualified needs a main contact")
	}
	if err := deals.AddContact(e.db, e.rep, d.ID, e.person.ID, deals.ContactInput{IsMain: boolp(true)}); err != nil {
		t.Fatal(err)
	}
	if _, err := deals.Move(e.db, e.rep, d.ID, deals.MoveInput{StageID: e.stages["QUALIFIED"]}); err != nil {
		t.Fatal(err)
	}
	// in Qualified, the main contact cannot be removed
	if err := deals.RemoveContact(e.db, e.rep, d.ID, e.person.ID); gateOf(t, err).Missing[0] != "main_contact" {
		t.Error("the main contact stays while the stage needs one")
	}
}

func boolp(b bool) *bool { return &b }

func TestHistoryRecordsEveryMoveAndDaysInStage(t *testing.T) {
	e := newEnv(t)
	start := e.now
	d := e.create(e.rep, deals.CreateInput{MainContactID: &e.person.ID, Patch: deals.Patch{AmountSet: true, Amount: f64(500000)}})
	e.now = start.Add(5 * 24 * time.Hour)
	if _, err := deals.Move(e.db, e.rep, d.ID, deals.MoveInput{StageID: e.stages["QUALIFIED"]}); err != nil {
		t.Fatal(err)
	}
	e.now = start.Add(12 * 24 * time.Hour)
	if _, err := deals.Move(e.db, e.peer, d.ID, deals.MoveInput{StageID: e.stages["NEGOTIATION"], Patch: deals.Patch{Expected: deals.DateField{Set: true, Value: day("2026-12-31")}}}); err != nil {
		t.Fatal(err)
	}
	e.now = start.Add(20 * 24 * time.Hour)
	// the deal's created_at is the real clock; set it to the start for age
	e.db.Model(&models.Deal{}).Where("id = ?", d.ID).Update("created_at", start)
	det, err := deals.Get(e.db, e.rep, d.ID)
	if err != nil {
		t.Fatal(err)
	}
	h := det.History
	if len(h) != 3 || h[0].FromStage != nil || h[1].FromStage.Name != "New lead" || h[2].ToStage.Name != "Negotiation" {
		t.Fatalf("history: %+v", h)
	}
	if h[0].DaysInStage != 5 || h[1].DaysInStage != 7 || h[2].DaysInStage != 8 {
		t.Errorf("days in each stage: %d %d %d", h[0].DaysInStage, h[1].DaysInStage, h[2].DaysInStage)
	}
	if h[2].MovedByID != e.peer.UserID.String() || !h[2].MovedAt.Equal(start.Add(12*24*time.Hour)) {
		t.Errorf("who and when: %+v", h[2])
	}
	if det.DaysInStage != 8 || det.AgeDays != 20 {
		t.Errorf("days in stage %d, age %d", det.DaysInStage, det.AgeDays)
	}
	var stored models.Deal
	e.db.First(&stored, "id = ?", d.ID)
	var last models.DealStageChange
	e.db.Where("deal_id = ?", d.ID).Order("moved_at DESC").First(&last)
	if !stored.StageEnteredAt.Equal(last.MovedAt) {
		t.Error("stage_entered_at is the newest history row")
	}
	// Won needs a close date, which the screen fills with today when the user wins the deal
	if det.NextStage == nil || det.NextStage.Name != "Won" || len(det.NextStage.Missing) != 1 || det.NextStage.Missing[0].Field != "close_date" {
		t.Errorf("next stage panel: %+v", det.NextStage)
	}
	// the timeline holds the deal's events
	p, err := profiles.DealTimeline(e.db, e.rep.Actor, d.ID, 1, 20)
	if err != nil || p.Total != 3 {
		t.Errorf("timeline entries: %v %v", p, err)
	}
}

func TestOverrideNeedsAManagerAndAReasonAndIsAudited(t *testing.T) {
	e := newEnv(t)
	d := e.create(e.rep, deals.CreateInput{})
	if _, err := deals.Move(e.db, e.rep, d.ID, deals.MoveInput{StageID: e.stages["PROPOSAL"], OverrideReason: "Customer asked for a proposal before budget"}); !errors.Is(err, deals.ErrForbidden) {
		t.Errorf("a rep cannot override: %v", err)
	}
	// a manager sees can_override on the gate answer
	_, err := deals.Move(e.db, e.admin, d.ID, deals.MoveInput{StageID: e.stages["PROPOSAL"]})
	if !gateOf(t, err).CanOverride {
		t.Error("a manager may override")
	}
	if _, err := deals.Move(e.db, e.admin, d.ID, deals.MoveInput{StageID: e.stages["PROPOSAL"], OverrideReason: "short"}); !errors.Is(err, deals.ErrInvalid) {
		t.Errorf("a reason is needed: %v", err)
	}
	res, err := deals.Move(e.db, e.admin, d.ID, deals.MoveInput{StageID: e.stages["PROPOSAL"], OverrideReason: "Tender deadline is Friday, value comes later"})
	if err != nil || !res.Override {
		t.Fatalf("override: %+v %v", res, err)
	}
	var h models.DealStageChange
	e.db.Where("deal_id = ? AND override = true", d.ID).First(&h)
	if h.OverrideReason == "" || !strings.Contains(h.MissingFields, "value") || h.MovedBy != e.admin.UserID {
		t.Errorf("override recorded: %+v", h)
	}
	var n int64
	e.db.Model(&models.AuditLog{}).Where("action = ? AND resource_id = ?", "DEAL_GATE_OVERRIDE", d.ID.String()).Count(&n)
	if n != 1 {
		t.Errorf("override audited once, got %d", n)
	}
	// a loss reason can never be overridden
	_, err = deals.Move(e.db, e.admin, d.ID, deals.MoveInput{StageID: e.stages["LOST"], OverrideReason: "Customer went quiet for months"})
	if g := gateOf(t, err); !g.Locked {
		t.Errorf("loss reason locked: %+v", g)
	}
}

func TestLostNeedsAReasonAndReopeningClearsIt(t *testing.T) {
	e := newEnv(t)
	d := e.create(e.rep, deals.CreateInput{})
	reasons, _ := deals.LossReasons(e.db, tenant, false)
	price := reasons[0].ID
	if _, err := deals.Move(e.db, e.rep, d.ID, deals.MoveInput{StageID: e.stages["LOST"]}); gateOf(t, err).Missing[0] != "loss_reason" {
		t.Error("Lost needs a loss reason")
	}
	if _, err := deals.Move(e.db, e.rep, d.ID, deals.MoveInput{StageID: e.stages["LOST"], Patch: deals.Patch{LossReasonSet: true, LossReasonID: &price}}); err != nil {
		t.Fatal(err)
	}
	got, _ := deals.Get(e.db, e.rep, d.ID)
	if got.Status != "lost" || got.LossReason == nil || got.LossReason.Label != "Price" || got.CloseDate == nil || *got.CloseDate != "2026-11-02" {
		t.Errorf("lost deal: %+v", got.DealView)
	}
	if _, err := deals.Move(e.db, e.rep, d.ID, deals.MoveInput{StageID: e.stages["NEW_LEAD"]}); err != nil {
		t.Fatal(err)
	}
	got, _ = deals.Get(e.db, e.rep, d.ID)
	if got.LossReason != nil || got.CloseDate != nil {
		t.Errorf("reopened deal keeps no loss reason or close date: %+v", got.DealView)
	}
	// an archived reason cannot be chosen
	archived := true
	if err := deals.UpdateLossReason(e.db, e.admin, price, nil, &archived); err != nil {
		t.Fatal(err)
	}
	if _, err := deals.Move(e.db, e.rep, d.ID, deals.MoveInput{StageID: e.stages["LOST"], Patch: deals.Patch{LossReasonSet: true, LossReasonID: &price}}); !errors.Is(err, deals.ErrInvalid) {
		t.Errorf("archived reason: %v", err)
	}
}

func TestWonDealsBecomeSignals(t *testing.T) {
	e := newEnv(t)
	d := e.create(e.rep, deals.CreateInput{MainContactID: &e.person.ID, Patch: deals.Patch{AmountSet: true, Amount: f64(40000), Currency: str("USD")}})
	if _, err := deals.Move(e.db, e.rep, d.ID, deals.MoveInput{StageID: e.stages["WON"]}); gateOf(t, err).Missing[0] != "close_date" {
		t.Error("Won needs a close date")
	}
	if _, err := deals.Move(e.db, e.rep, d.ID, deals.MoveInput{StageID: e.stages["WON"], Patch: deals.Patch{CloseDate: deals.DateField{Set: true, Value: day("2026-11-01")}}}); err != nil {
		t.Fatal(err)
	}
	signals := func() map[string]models.LeadSignal {
		var rows []models.LeadSignal
		e.db.Where("origin_kind = ? AND origin_id = ?", models.SignalOriginDeal, d.ID).Find(&rows)
		out := map[string]models.LeadSignal{}
		for _, r := range rows {
			out[r.Field] = r
		}
		return out
	}
	s := signals()
	if s["deal_value"].Value != "USD 40000.00" || s["deal_won_date"].Value != "2026-11-01" || len(s) != 2 {
		t.Fatalf("won signals: %+v", s)
	}
	v := s["deal_value"]
	if v.SignalType != deals.SignalType || v.Category != "FINANCIAL" || v.SourceType != "DEAL" || *v.AccountID != e.company.ID || v.ContactID == nil || *v.ContactID != e.person.ID {
		t.Errorf("signal tags: %+v", v)
	}
	// an edit while Won updates the signal
	if _, err := deals.Update(e.db, e.rep, d.ID, deals.Patch{AmountSet: true, Amount: f64(45000.5)}); err != nil {
		t.Fatal(err)
	}
	if got := signals()["deal_value"].Value; got != "USD 45000.50" {
		t.Errorf("updated signal: %s", got)
	}
	// the capture signals list shows it, masked for people without deals.view_value
	csvc := captures.NewService(nil, nil, nil)
	csvc.Deals = deals.Access{}
	list, err := csvc.Signals(e.db, e.rep.Actor, nil, &e.company.ID)
	if err != nil || len(list) != 2 {
		t.Fatalf("signals list: %v %v", list, err)
	}
	if _, err := deals.Move(e.db, e.rep, d.ID, deals.MoveInput{StageID: e.stages["NEGOTIATION"], Patch: deals.Patch{Expected: deals.DateField{Set: true, Value: day("2026-12-01")}}}); err != nil {
		t.Fatal(err)
	}
	if len(signals()) != 0 {
		t.Error("leaving Won takes the signals back")
	}
	// winning again works: the unique index on lead_signals is not blocked by old rows
	if _, err := deals.Move(e.db, e.rep, d.ID, deals.MoveInput{StageID: e.stages["WON"], Patch: deals.Patch{CloseDate: deals.DateField{Set: true, Value: day("2026-11-03")}}}); err != nil {
		t.Fatal(err)
	}
	if len(signals()) != 2 {
		t.Error("won again")
	}
}

func TestCurrencyTotalsAndMasking(t *testing.T) {
	e := newEnv(t)
	e.create(e.rep, deals.CreateInput{Title: "A", Patch: deals.Patch{AmountSet: true, Amount: f64(1200000)}})
	e.create(e.rep, deals.CreateInput{Title: "B", Patch: deals.Patch{AmountSet: true, Amount: f64(40000), Currency: str("USD")}})
	e.create(e.rep, deals.CreateInput{Title: "C", Patch: deals.Patch{AmountSet: true, Amount: f64(10000), Currency: str("CNY")}})
	if _, err := deals.SetRate(e.db, e.admin, deals.RateInput{Currency: "USD", Rate: 25, EffectiveDate: *day("2026-10-01")}); err != nil {
		t.Fatal(err)
	}
	if _, err := deals.SetRate(e.db, e.admin, deals.RateInput{Currency: "USD", Rate: 26.5, EffectiveDate: *day("2026-11-01")}); err != nil {
		t.Fatal(err)
	}
	// a rate from the future is not used yet
	if _, err := deals.SetRate(e.db, e.admin, deals.RateInput{Currency: "USD", Rate: 99, EffectiveDate: *day("2026-12-01")}); err != nil {
		t.Fatal(err)
	}
	if _, err := deals.SetRate(e.db, e.rep, deals.RateInput{Currency: "GBP", Rate: 33, EffectiveDate: *day("2026-11-01")}); !errors.Is(err, deals.ErrForbidden) {
		t.Errorf("only admins set rates: %v", err)
	}
	s, err := deals.Summary(e.db, e.rep, deals.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	if s.Open.Count != 3 || s.Open.Total == nil || *s.Open.Total != 1200000+40000*26.5 || !s.Approximate {
		t.Errorf("open total: %+v", s.Open)
	}
	if s.Open.TotalDisplay != "ZMW 2,260,000" {
		t.Errorf("display: %s", s.Open.TotalDisplay)
	}
	if len(s.Unconverted) != 1 || s.Unconverted[0].Currency != "CNY" {
		t.Errorf("CNY has no rate: %+v", s.Unconverted)
	}
	p, _ := deals.List(e.db, e.rep, deals.Filter{Currency: "USD"})
	if p.Total != 1 || p.Items[0].AmountDisplay != "USD 40,000" || *p.Items[0].BaseAmount != 1060000 {
		t.Errorf("USD deal: %+v", p.Items)
	}
	p, _ = deals.List(e.db, e.rep, deals.Filter{MinValue: f64(1000000), Sort: "-value"})
	if p.Total != 2 || p.Items[0].Title != "A" {
		t.Errorf("value range in base currency: %d %v", p.Total, p.Items)
	}
	// a role without deals.view_value sees masked amounts and cannot filter by value
	masked := e.rep
	masked.ViewValue = false
	p, _ = deals.List(e.db, masked, deals.Filter{Currency: "USD"})
	if it := p.Items[0]; it.Amount != nil || it.AmountDisplay != "USD •••••" || !it.ValueMasked || it.BaseAmount != nil {
		t.Errorf("masked deal: %+v", it)
	}
	if _, err := deals.List(e.db, masked, deals.Filter{MinValue: f64(1)}); !errors.Is(err, deals.ErrForbidden) {
		t.Errorf("value filter refused: %v", err)
	}
	if _, err := deals.List(e.db, masked, deals.Filter{Sort: "value"}); !errors.Is(err, deals.ErrForbidden) {
		t.Errorf("value sort refused: %v", err)
	}
	ms, _ := deals.Summary(e.db, masked, deals.Filter{})
	if ms.Open.Total != nil || !ms.ValueMasked {
		t.Errorf("masked totals: %+v", ms.Open)
	}
	d := p.Items[0]
	id, _ := uuid.Parse(d.ID)
	if _, err := deals.Update(e.db, masked, id, deals.Patch{AmountSet: true, Amount: f64(1)}); !errors.Is(err, deals.ErrForbidden) {
		t.Errorf("a masked role cannot change values: %v", err)
	}
}

func TestScopeFollowsOwnerAndDepartment(t *testing.T) {
	e := newEnv(t)
	d := e.create(e.rep, deals.CreateInput{})
	if _, err := deals.Load(e.db, e.peer, d.ID); err != nil {
		t.Errorf("same department sees it: %v", err)
	}
	if _, err := deals.Get(e.db, e.other, d.ID); !errors.Is(err, deals.ErrNotFound) {
		t.Errorf("another department does not: %v", err)
	}
	if _, err := deals.Move(e.db, e.other, d.ID, deals.MoveInput{StageID: e.stages["QUALIFIED"]}); !errors.Is(err, deals.ErrNotFound) {
		t.Errorf("nor can it move it: %v", err)
	}
	if p, _ := deals.List(e.db, e.other, deals.Filter{}); p.Total != 0 {
		t.Error("nor list it")
	}
	if p, _ := deals.List(e.db, e.admin, deals.Filter{}); p.Total != 1 {
		t.Error("admins see every deal")
	}
	// deal entries on the company timeline follow the deal's access
	if _, err := deals.AddNote(e.db, e.rep, d.ID, deals.NoteInput{Summary: "Called about the quote"}); err != nil {
		t.Fatal(err)
	}
	mine, _ := profiles.Timeline(e.db, e.rep.Actor, profiles.EntityCompany, e.company.ID, 1, 50)
	theirs, _ := profiles.Timeline(e.db, e.other.Actor, profiles.EntityCompany, e.company.ID, 1, 50)
	if mine.Total != 2 || theirs.Total != 0 {
		t.Errorf("company timeline: mine %d theirs %d", mine.Total, theirs.Total)
	}
	// a new owner in another department moves the deal to that department's scope
	o := e.other.UserID
	if _, err := deals.Update(e.db, e.admin, d.ID, deals.Patch{OwnerID: &o}); err != nil {
		t.Fatal(err)
	}
	if _, err := deals.Load(e.db, e.other, d.ID); err != nil {
		t.Errorf("the new owner sees it: %v", err)
	}
	if _, err := deals.Load(e.db, e.rep, d.ID); !errors.Is(err, deals.ErrNotFound) {
		t.Errorf("the old department no longer does: %v", err)
	}
}

func TestCreateFromACapturedLead(t *testing.T) {
	e := newEnv(t)
	c := models.Capture{CreatedBy: e.rep.UserID, Method: "CARD", Status: "CONFIRMED", EventName: "Mulungushi Expo 2026", AccountID: &e.company.ID, ContactID: &e.person.ID}
	c.TenantID = tenant
	e.db.Create(&c)
	entry := models.ProfileInteraction{AccountID: &e.company.ID, ContactID: &e.person.ID, Kind: "CARD_SCAN", Summary: "Card read, 10:00", SourceRef: c.ID.String(), OccurredAt: e.now}
	entry.TenantID = tenant
	e.db.Create(&entry)
	d, _, err := deals.Create(e.db, e.rep, deals.CreateInput{Title: "From the expo", CaptureID: &c.ID})
	if err != nil {
		t.Fatal(err)
	}
	got, _ := deals.Get(e.db, e.rep, d.ID)
	if got.Source != "CAPTURE" || got.LeadSource != "Mulungushi Expo 2026" || got.Company.ID != e.company.ID.String() || got.MainContact == nil || got.MainContact.ID != e.person.ID.String() {
		t.Errorf("deal from the lead: %+v", got.DealView)
	}
	if len(got.Committee) != 1 || got.Committee[0].Role != "DECISION_MAKER" || got.Committee[0].Email != profiles.MaskEmail(e.person.Email) {
		t.Errorf("committee from the lead, with the profile's buying role and masked email: %+v", got.Committee)
	}
	p, _ := profiles.DealTimeline(e.db, e.rep.Actor, d.ID, 1, 20)
	if p.Total != 2 {
		t.Errorf("the capture's entry is on the deal timeline: %d", p.Total)
	}
	pending := models.Capture{CreatedBy: e.rep.UserID, Method: "NOTE", Status: "NEEDS_REVIEW"}
	pending.TenantID = tenant
	e.db.Create(&pending)
	if _, _, err := deals.Create(e.db, e.rep, deals.CreateInput{Title: "Too early", CaptureID: &pending.ID}); !errors.Is(err, deals.ErrInvalid) {
		t.Errorf("an unconfirmed lead is refused: %v", err)
	}
	// one lead, one open deal, unless the user asks for another
	_, _, err = deals.Create(e.db, e.rep, deals.CreateInput{Title: "Again", CaptureID: &c.ID})
	var dup *deals.DuplicateCaptureError
	if !errors.As(err, &dup) || dup.DealID != d.ID || dup.Reference != d.Reference {
		t.Errorf("second deal for the lead: %v", err)
	}
	if _, _, err := deals.Create(e.db, e.rep, deals.CreateInput{Title: "Another one", CaptureID: &c.ID, AllowDuplicate: true}); err != nil {
		t.Errorf("allowed duplicate: %v", err)
	}
}

func TestContractsLinkToRealDeals(t *testing.T) {
	e := newEnv(t)
	d := e.create(e.admin, deals.CreateInput{})
	doc := models.Document{Title: "Agreement", FileName: "a.txt", FilePath: "x/a.txt", OwnerID: e.admin.UserID, CreatedByID: e.admin.UserID, VisibilityLevel: "public", Version: 1}
	doc.TenantID = tenant
	e.db.Create(&doc)
	// a typed id that lines up (same reference, same company) is linked on start
	typed := models.Contract{DocumentID: doc.ID, AccountID: e.company.ID, DealID: strings.ToLower(d.Reference), Title: "Old", CreatedBy: e.admin.UserID, Stage: "DONE"}
	typed.TenantID = tenant
	e.db.Create(&typed)
	other := models.Account{Name: "Other Ltd"}
	other.TenantID = tenant
	e.db.Create(&other)
	doc2 := doc
	doc2.ID = uuid.Nil
	e.db.Create(&doc2)
	mismatch := models.Contract{DocumentID: doc2.ID, AccountID: other.ID, DealID: d.Reference, Title: "Other", CreatedBy: e.admin.UserID, Stage: "DONE"}
	mismatch.TenantID = tenant
	e.db.Create(&mismatch)
	if err := deals.LinkTypedContracts(e.db); err != nil {
		t.Fatal(err)
	}
	e.db.First(&typed, "id = ?", typed.ID)
	e.db.First(&mismatch, "id = ?", mismatch.ID)
	if typed.DealRef == nil || *typed.DealRef != d.ID {
		t.Error("the matching typed id is linked")
	}
	if mismatch.DealRef != nil {
		t.Error("a typed id on another company is not")
	}
	got, _ := deals.Get(e.db, e.admin, d.ID)
	if len(got.Contracts) != 1 || got.Contracts[0].ID != typed.ID.String() {
		t.Errorf("the deal lists its contract: %+v", got.Contracts)
	}
	// the picker refuses a deal with another company
	svc := contracts.NewService(nil, nil, nil, "")
	svc.Deals = deals.Access{}
	if _, err := svc.Update(e.db, e.admin.Actor, mismatch.ID, contracts.UpdateInput{DealRefSet: true, DealRef: &d.ID}); !errors.Is(err, contracts.ErrInvalid) {
		t.Errorf("deal with another company: %v", err)
	}
	if _, err := svc.Update(e.db, e.admin.Actor, typed.ID, contracts.UpdateInput{DealRefSet: true}); err != nil {
		t.Fatal(err)
	}
	// an unlinked contract stays unlinked after the next start
	if err := deals.LinkTypedContracts(e.db); err != nil {
		t.Fatal(err)
	}
	var after models.Contract
	e.db.First(&after, "id = ?", typed.ID)
	if after.DealRef != nil || after.DealID != "" {
		t.Errorf("unlinking clears the typed id so it is not linked again: %v %q", after.DealRef, after.DealID)
	}
	if _, err := svc.Update(e.db, e.admin.Actor, typed.ID, contracts.UpdateInput{DealRefSet: true, DealRef: &d.ID}); err != nil {
		t.Fatal(err)
	}
	e.db.First(&typed, "id = ?", typed.ID)
	if typed.DealID != d.Reference {
		t.Errorf("the typed id follows the picked deal: %s", typed.DealID)
	}
}

func TestCompanyMergeMovesDeals(t *testing.T) {
	e := newEnv(t)
	dup := models.Account{Name: "Mukuba Copper"}
	dup.TenantID = tenant
	e.db.Create(&dup)
	d := e.create(e.admin, deals.CreateInput{CompanyID: &dup.ID})
	if _, err := profiles.MergeCompanies(e.db, e.admin.Actor, e.company.ID, dup.ID); err != nil {
		t.Fatal(err)
	}
	got, _ := deals.Load(e.db, e.admin, d.ID)
	if got.AccountID != e.company.ID {
		t.Error("the deal follows the merged company")
	}
}

func TestDemoSeedIsIdempotent(t *testing.T) {
	e := newEnv(t)
	if err := profiles.SeedDemo(e.db, tenant, nil); err != nil {
		t.Fatal(err)
	}
	deals.Now = func() time.Time { return time.Now().UTC() }
	if err := demo.Seed(e.db, tenant, nil); err != nil {
		t.Fatal(err)
	}
	if err := demo.Seed(e.db, tenant, nil); err != nil {
		t.Fatal(err)
	}
	var n int64
	e.db.Model(&models.Deal{}).Count(&n)
	if n != 10 {
		t.Errorf("demo deals: %d", n)
	}
	var won int64
	e.db.Model(&models.LeadSignal{}).Where("origin_kind = 'DEAL'").Count(&won)
	if won != 2 {
		t.Errorf("the won demo deal has its signals: %d", won)
	}
	s, _ := deals.Summary(e.db, e.admin, deals.Filter{})
	if s.Open.Count != 8 || s.Won.Count != 1 || s.Lost.Count != 1 || len(s.Unconverted) != 0 || s.RatesStale {
		t.Errorf("demo summary: %+v", s)
	}
	covered := map[string]bool{}
	for _, st := range s.ByStage {
		if st.Count > 0 {
			covered[st.Name] = true
		}
	}
	for _, name := range []string{"New lead", "Qualified", "Tender", "Proposal", "Negotiation", "Won", "Lost"} {
		if !covered[name] {
			t.Errorf("no demo deal in %s", name)
		}
	}
	var overrides, linked int64
	e.db.Model(&models.DealStageChange{}).Where("override = true AND override_reason <> ''").Count(&overrides)
	e.db.Model(&models.Contract{}).Where("deal_ref IS NOT NULL").Count(&linked)
	if overrides != 1 || linked != 1 {
		t.Errorf("override %d, linked contract %d", overrides, linked)
	}
	if p, _ := deals.List(e.db, e.admin, deals.Filter{Overdue: true}); p.Total != 1 {
		t.Errorf("overdue demo deals: %d", p.Total)
	}
	if p, _ := deals.List(e.db, e.admin, deals.Filter{Stuck: true}); p.Total != 1 || !p.Items[0].Stuck {
		t.Errorf("stuck demo deals: %d", p.Total)
	}
}

func TestStaleMovesAreRefused(t *testing.T) {
	e := newEnv(t)
	d := e.create(e.rep, deals.CreateInput{MainContactID: &e.person.ID})
	from := e.stages["NEW_LEAD"]
	if _, err := deals.Move(e.db, e.peer, d.ID, deals.MoveInput{StageID: e.stages["QUALIFIED"], FromStageID: &from}); err != nil {
		t.Fatal(err)
	}
	// the rep's screen still shows New lead
	_, err := deals.Move(e.db, e.rep, d.ID, deals.MoveInput{StageID: e.stages["LOST"], FromStageID: &from})
	var changed *deals.StageChangedError
	if !errors.As(err, &changed) {
		t.Fatalf("a move from a stale screen: %v", err)
	}
	var n int64
	e.db.Model(&models.DealStageChange{}).Where("deal_id = ?", d.ID).Count(&n)
	if n != 2 {
		t.Errorf("nothing changed: %d history rows", n)
	}
}

func TestCreateRetriesWithTheSameKeyMakeOneDeal(t *testing.T) {
	e := newEnv(t)
	in := deals.CreateInput{Title: "From a phone", CompanyID: &e.company.ID, ClientKey: "k-123"}
	a, existed, err := deals.Create(e.db, e.rep, in)
	if err != nil || existed {
		t.Fatal(err)
	}
	b, existed, err := deals.Create(e.db, e.rep, in)
	if err != nil || !existed || b.ID != a.ID {
		t.Errorf("retry: %v %v %v", b, existed, err)
	}
	// the key is per user
	c, existed, err := deals.Create(e.db, e.peer, in)
	if err != nil || existed || c.ID == a.ID {
		t.Errorf("another user's key: %v %v", existed, err)
	}
	if _, _, err := deals.Create(e.db, e.rep, deals.CreateInput{Title: "x", CompanyID: &e.company.ID, ClientKey: "bad key!"}); !errors.Is(err, deals.ErrInvalid) {
		t.Errorf("invalid key: %v", err)
	}
}

func TestExternalRefsMatchTypedContractIDs(t *testing.T) {
	e := newEnv(t)
	doc := models.Document{Title: "Old agreement", FileName: "a.txt", FilePath: "x/a.txt", OwnerID: e.admin.UserID, CreatedByID: e.admin.UserID, VisibilityLevel: "public", Version: 1, DocumentType: "contract"}
	doc.TenantID = tenant
	e.db.Create(&doc)
	old := models.Contract{DocumentID: doc.ID, AccountID: e.company.ID, DealID: "crm 88", Title: "Old", CreatedBy: e.admin.UserID, Stage: "DONE"}
	old.TenantID = tenant
	e.db.Create(&old)
	d := e.create(e.admin, deals.CreateInput{})
	got, _ := deals.Get(e.db, e.admin, d.ID)
	if len(got.Contracts) != 0 || len(got.Unlinked) != 1 || got.Unlinked[0].DealID != "crm 88" {
		t.Fatalf("unlinked contracts of the company: %+v %+v", got.Contracts, got.Unlinked)
	}
	ref := "CRM-88"
	if _, err := deals.Update(e.db, e.admin, d.ID, deals.Patch{ExternalRef: &ref}); err != nil {
		t.Fatal(err)
	}
	e.db.First(&old, "id = ?", old.ID)
	if old.DealRef != nil {
		t.Error("CRM-88 does not match crm 88: only case and spaces are ignored")
	}
	ref = "CRM88"
	if _, err := deals.Update(e.db, e.admin, d.ID, deals.Patch{ExternalRef: &ref}); err != nil {
		t.Fatal(err)
	}
	e.db.First(&old, "id = ?", old.ID)
	if old.DealRef == nil || *old.DealRef != d.ID {
		t.Error("the external ref links the typed contract id")
	}
	other := e.create(e.admin, deals.CreateInput{Title: "Other"})
	dupe := "crm 88"
	if _, err := deals.Update(e.db, e.admin, other.ID, deals.Patch{ExternalRef: &dupe}); !errors.Is(err, deals.ErrConflict) {
		t.Errorf("external refs are unique: %v", err)
	}
}

func TestDeleteRules(t *testing.T) {
	e := newEnv(t)
	d := e.create(e.admin, deals.CreateInput{Patch: deals.Patch{AmountSet: true, Amount: f64(100)}})
	if _, err := deals.Move(e.db, e.admin, d.ID, deals.MoveInput{StageID: e.stages["WON"], Patch: deals.Patch{CloseDate: deals.DateField{Set: true, Value: day("2026-11-01")}}}); err != nil {
		t.Fatal(err)
	}
	doc := models.Document{Title: "Agreement", FileName: "a.txt", FilePath: "x/a.txt", OwnerID: e.admin.UserID, CreatedByID: e.admin.UserID, VisibilityLevel: "public", Version: 1, DocumentType: "contract"}
	doc.TenantID = tenant
	e.db.Create(&doc)
	c := models.Contract{DocumentID: doc.ID, AccountID: e.company.ID, DealRef: &d.ID, Title: "Signed", CreatedBy: e.admin.UserID, Stage: "DONE"}
	c.TenantID = tenant
	e.db.Create(&c)
	if err := deals.Delete(e.db, e.admin, d.ID); !errors.Is(err, deals.ErrHasContract) {
		t.Errorf("a won deal with a contract stays: %v", err)
	}
	e.db.Model(&models.Contract{}).Where("id = ?", c.ID).Update("deal_ref", nil)
	if err := deals.Delete(e.db, e.admin, d.ID); err != nil {
		t.Fatal(err)
	}
	var n int64
	e.db.Model(&models.LeadSignal{}).Where("origin_id = ?", d.ID).Count(&n)
	if n != 0 {
		t.Error("its signals go with it")
	}
	tl, _ := profiles.Timeline(e.db, e.admin.Actor, profiles.EntityCompany, e.company.ID, 1, 50)
	if tl.Total != 0 {
		t.Errorf("its timeline entries are hidden: %d", tl.Total)
	}
}

func TestRemovingAStageMovesItsDeals(t *testing.T) {
	e := newEnv(t)
	q := e.stages["QUALIFIED"]
	d := e.create(e.rep, deals.CreateInput{MainContactID: &e.person.ID, StageID: &q})
	target := e.stages["PROPOSAL"] // its gate is not applied: the deal has no value
	moved, err := deals.RemoveStage(e.db, e.admin, q, &target)
	if err != nil || moved != 1 {
		t.Fatalf("remove with move: %d %v", moved, err)
	}
	got, _ := deals.Get(e.db, e.admin, d.ID)
	last := got.History[len(got.History)-1]
	if got.Stage.ID != target.String() || !last.System || last.Note != "Stage removed" || last.Override {
		t.Errorf("system move: %+v", last)
	}
	if len(got.NextStage.Missing) == 0 && got.Stage.Name != "Proposal" {
		t.Error("the deal is in Proposal")
	}
	var audits int64
	e.db.Model(&models.AuditLog{}).Where("action = ? AND resource_id = ?", "DEAL_SYSTEM_MOVE", d.ID.String()).Count(&audits)
	if audits != 1 {
		t.Errorf("system move audited: %d", audits)
	}
}

func TestClosedDealsKeepTheRateOfTheirCloseDate(t *testing.T) {
	e := newEnv(t)
	d := e.create(e.rep, deals.CreateInput{Patch: deals.Patch{AmountSet: true, Amount: f64(1000), Currency: str("USD")}})
	open := e.create(e.rep, deals.CreateInput{Title: "Open", Patch: deals.Patch{AmountSet: true, Amount: f64(1000), Currency: str("USD")}})
	_ = open
	deals.SetRate(e.db, e.admin, deals.RateInput{Currency: "USD", Rate: 20, EffectiveDate: *day("2026-10-01")})
	if _, err := deals.Move(e.db, e.rep, d.ID, deals.MoveInput{StageID: e.stages["WON"], Patch: deals.Patch{CloseDate: deals.DateField{Set: true, Value: day("2026-10-15")}}}); err != nil {
		t.Fatal(err)
	}
	var h models.DealStageChange
	e.db.Where("deal_id = ? AND to_stage_kind = 'WON'", d.ID).First(&h)
	if h.Rate == nil || *h.Rate != 20 || h.BaseAmountMinor == nil || *h.BaseAmountMinor != 2000000 {
		t.Errorf("history keeps the rate and base value: %v %v", h.Rate, h.BaseAmountMinor)
	}
	deals.SetRate(e.db, e.admin, deals.RateInput{Currency: "USD", Rate: 30, EffectiveDate: *day("2026-11-01")})
	s, _ := deals.Summary(e.db, e.rep, deals.Filter{})
	if *s.Won.Total != 20000 || *s.Open.Total != 30000 {
		t.Errorf("won at the close date's rate, open at today's: won %v open %v", *s.Won.Total, *s.Open.Total)
	}
	p, _ := deals.List(e.db, e.rep, deals.Filter{Status: "won", MinValue: f64(19999), MaxValue: f64(20001)})
	if p.Total != 1 {
		t.Error("value filters use the same rates")
	}
	// rates go stale after 30 days
	e.now = e.now.AddDate(0, 0, 45)
	s, _ = deals.Summary(e.db, e.rep, deals.Filter{})
	if !s.RatesStale || len(s.StaleCurrencies) != 1 || s.StaleCurrencies[0] != "USD" {
		t.Errorf("stale rates: %v %v", s.RatesStale, s.StaleCurrencies)
	}
}

func TestOverdueAndStuck(t *testing.T) {
	e := newEnv(t)
	step := "Call back"
	d := e.create(e.rep, deals.CreateInput{Patch: deals.Patch{NextStep: &step, NextStepDate: deals.DateField{Set: true, Value: day("2026-11-05")}}})
	e.now = e.now.AddDate(0, 0, 10) // 12 Nov: next step overdue, 10 days in New lead (expected 14)
	got, _ := deals.Get(e.db, e.rep, d.ID)
	if !got.NextStepOverdue || got.Stuck {
		t.Errorf("overdue %v stuck %v", got.NextStepOverdue, got.Stuck)
	}
	e.now = e.now.AddDate(0, 0, 5)
	got, _ = deals.Get(e.db, e.rep, d.ID)
	if !got.Stuck || got.ExpectedDays == nil || *got.ExpectedDays != 14 {
		t.Errorf("stuck after 15 days: %v", got.Stuck)
	}
	if p, _ := deals.List(e.db, e.rep, deals.Filter{Stuck: true, Overdue: true}); p.Total != 1 {
		t.Errorf("filters: %d", p.Total)
	}
}
