// Package demo loads the demo deals: the one place to change them. It runs for
// the default tenant in development and staging only (see main.go), after the
// ProfileIQ demo seed, and is idempotent: a deal whose title already exists for
// the tenant is skipped and nothing existing is changed. Stage history is
// backdated so days in stage and deal age show varied, real numbers.
//
// It lives apart from package deals because the Won deal gets a demo contract,
// and ContractIQ itself uses package deals.
package demo

import (
	"fmt"
	"strings"
	"time"

	"backend/models"
	"backend/modules/contracts"
	"backend/modules/deals"
	"backend/modules/profiles"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

const tenderStage = "Tender"

type move struct {
	Stage    string // stage key, or the name "Tender"
	DaysAgo  int
	Override string // a manager's reason for moving past the gate
}

type demoDeal struct {
	Title, Company, Currency, LossReason, NextStep, ExternalRef string
	Amount                                                      float64
	Main                                                        string // person email
	Others                                                      map[string]string
	Competitors                                                 []string
	ExpectedIn, NextStepIn                                      int // days from today; 0 leaves it empty
	Moves                                                       []move
	Contract                                                    bool // a demo contract linked to the won deal
}

var demoDeals = []demoDeal{
	{Title: "Site safety equipment 2027", Company: "Mukuba Copper Ltd", Currency: "ZMW", Amount: 1200000,
		Main: "bwalya.mwansa@mukubacopper.example.com", Others: map[string]string{"chanda.example@mukubacopper.example.com": "INFLUENCER"},
		Competitors: []string{"Copperbelt Safety Supplies (demo)"}, ExpectedIn: 30, NextStep: "Send the revised quote", NextStepIn: 3,
		Moves: []move{{"NEW_LEAD", 40, ""}, {"QUALIFIED", 31, ""}, {"PROPOSAL", 18, ""}, {"NEGOTIATION", 6, ""}}},
	{Title: "Tailings monitoring tender", Company: "Mukuba Copper Ltd", Currency: "ZMW", Amount: 2750000, ExternalRef: "MUK-RFP-2026-14",
		Main: "chanda.example@mukubacopper.example.com", Competitors: []string{"Kafue Instruments (demo)", "Lusaka Sensors (demo)"},
		ExpectedIn: 70, NextStep: "Submit the tender documents", NextStepIn: 9,
		Moves: []move{{"NEW_LEAD", 28, ""}, {"QUALIFIED", 22, ""}, {tenderStage, 12, ""}}},
	{Title: "Cold-chain monitoring", Company: "Kafue Sample Foods Ltd", Currency: "USD", Amount: 40000,
		Main: "mutale.demo@kafuefoods.example.com", Others: map[string]string{"namukolo.sample@kafuefoods.example.com": "PROCUREMENT"},
		ExpectedIn: 45, NextStep: "Demo for the finance team", NextStepIn: 6,
		Moves: []move{{"NEW_LEAD", 21, ""}, {"QUALIFIED", 14, ""}, {"PROPOSAL", 4, ""}}},
	{Title: "Warehouse racking", Company: "Kafue Sample Foods Ltd", Currency: "ZMW", Amount: 210000,
		Main: "namukolo.sample@kafuefoods.example.com", ExpectedIn: 35,
		Moves: []move{{"NEW_LEAD", 9, ""}, {"PROPOSAL", 5, "Customer asked for a quote at the trade fair. The next step is agreed after they read it."}}},
	{Title: "Fleet telematics for 40 trucks", Company: "Zambezi Demo Logistics Plc", Currency: "USD", Amount: 85000,
		Main: "kondwani.test@zambezilogistics.example.com", NextStep: "Kick-off with the fleet team", NextStepIn: 5, Contract: true, ExpectedIn: -12,
		Moves: []move{{"NEW_LEAD", 75, ""}, {"QUALIFIED", 60, ""}, {"PROPOSAL", 44, ""}, {"NEGOTIATION", 25, ""}, {"WON", 10, ""}}},
	{Title: "Lodge booking system", Company: "Luangwa Example Tourism Ltd", Currency: "ZMW", Amount: 350000,
		Main: "thandiwe.placeholder@luangwatourism.example.com", ExpectedIn: 90,
		Moves: []move{{"NEW_LEAD", 3, ""}}},
	{Title: "Out-grower payments platform", Company: "Chambeshi Sample Agro Ltd", Currency: "EUR", Amount: 25000,
		Main: "mwila.fictional@chambeshiagro.example.com", ExpectedIn: 60, NextStep: "Agree the pilot scope", NextStepIn: -2,
		Moves: []move{{"NEW_LEAD", 26, ""}, {"QUALIFIED", 12, ""}}},
	{Title: "Solar install financing", Company: "Kariba Demo Energy Ltd", Currency: "GBP", Amount: 60000, LossReason: "Chose a competitor",
		Main: "lubuto.imaginary@karibaenergy.example.com", Competitors: []string{"Southern Grid Finance (demo)"},
		NextStep: "Answer the board's financing questions", NextStepIn: -25,
		Moves: []move{{"NEW_LEAD", 70, ""}, {"QUALIFIED", 55, ""}, {"PROPOSAL", 38, ""}, {"LOST", 20, ""}}},
	{Title: "Kiln sensor retrofit", Company: "Ndola Example Cement Plc", Currency: "CNY", Amount: 900000,
		Main: "natasha.mock@ndolacement.example.com", ExpectedIn: 50, NextStep: "Site visit with the plant manager", NextStepIn: 10,
		Moves: []move{{"NEW_LEAD", 33, ""}, {"QUALIFIED", 20, ""}, {"PROPOSAL", 9, ""}}},
	{Title: "Contractor onboarding portal", Company: "Mukuba Copper Services Ltd", Currency: "ZMW", Amount: 480000,
		Main: "sepiso.moved@services.mukubacopper.example.com", ExpectedIn: 75, NextStep: "Follow up on the security review", NextStepIn: 4,
		Moves: []move{{"NEW_LEAD", 45, ""}, {"QUALIFIED", 30, ""}}}, // stuck: 30 days in a 21-day stage
}

// demoRates are clearly demo exchange rates (1 unit in ZMW). The older set shows
// that won deals keep the rate of their close date.
var demoRates = []struct {
	DaysAgo int
	Rates   map[string]float64
}{
	{60, map[string]float64{"USD": 25.9, "GBP": 32.8, "EUR": 28.1, "CNY": 3.58}},
	{7, map[string]float64{"USD": 26.5, "GBP": 33.4, "EUR": 28.7, "CNY": 3.65}},
}

// Seed creates the demo deals, the Tender stage, the demo rates and the demo
// contract for one tenant.
func Seed(db *gorm.DB, tenantID string, logger *zap.SugaredLogger) error {
	if err := deals.EnsureDefaults(db, tenantID); err != nil {
		return err
	}
	q := func() *gorm.DB { return db.Session(&gorm.Session{NewDB: true}) }
	var owner models.User
	if err := q().Where("tenant_id = ? AND is_active = true", tenantID).
		Order("CASE role_slug WHEN 'super_admin' THEN 0 WHEN 'admin' THEN 1 ELSE 2 END, created_at").First(&owner).Error; err != nil {
		return nil // no users yet: nothing to own the deals
	}
	a := deals.SystemActor(tenantID)
	a.UserID, a.User = owner.ID, &owner

	var rateCount int64
	q().Model(&models.CurrencyRate{}).Where("tenant_id = ?", tenantID).Count(&rateCount)
	if rateCount == 0 {
		for _, set := range demoRates {
			day := time.Now().UTC().AddDate(0, 0, -set.DaysAgo)
			for cur, r := range set.Rates {
				if _, err := deals.SetRate(db, a, deals.RateInput{Currency: cur, Rate: r, EffectiveDate: day}); err != nil {
					return err
				}
			}
		}
	}

	realNow := deals.Now
	defer func() { deals.Now = realNow }()
	created := 0
	for _, dd := range demoDeals {
		var n int64
		q().Model(&models.Deal{}).Where("tenant_id = ? AND title = ?", tenantID, dd.Title).Count(&n)
		if n > 0 {
			continue
		}
		var acc models.Account
		if q().Where("tenant_id = ? AND normalized_name = ? AND merged_into_id IS NULL", tenantID, profiles.NormalizeCompanyName(dd.Company)).First(&acc).Error != nil {
			continue // the company demo seed has not run
		}
		if err := seedDeal(db, a, acc, dd, realNow); err != nil {
			return fmt.Errorf("demo deal %q: %w", dd.Title, err)
		}
		created++
	}
	if logger != nil && created > 0 {
		logger.Infof("Deals demo seed: %d deals created for tenant %s", created, tenantID)
	}
	return nil
}

func stageIDs(db *gorm.DB, a deals.Actor) (map[string]uuid.UUID, error) {
	stages, err := deals.LoadStages(db, a.TenantID)
	if err != nil {
		return nil, err
	}
	ids := map[string]uuid.UUID{}
	for _, s := range stages {
		ids[s.Key] = s.ID
		if s.Kind == deals.KindOpen && strings.EqualFold(s.Name, tenderStage) {
			ids[tenderStage] = s.ID
		}
	}
	if _, ok := ids[tenderStage]; !ok {
		// the organisation's own stage between Qualified and Proposal
		after := ids["QUALIFIED"]
		name, days := tenderStage, 30
		in := deals.StageInput{Name: &name, RequiredFields: &[]string{deals.FieldValue, deals.FieldCompetitors}, ExpectedDays: &days}
		if after != uuid.Nil {
			in.AfterStageID = &after
		}
		s, err := deals.AddStage(db, a, in)
		if err != nil {
			return nil, err
		}
		ids[tenderStage] = s.ID
	}
	return ids, nil
}

func seedDeal(db *gorm.DB, a deals.Actor, acc models.Account, dd demoDeal, realNow func() time.Time) error {
	q := func() *gorm.DB { return db.Session(&gorm.Session{NewDB: true}) }
	stageID, err := stageIDs(db, a)
	if err != nil {
		return err
	}
	personID := func(email string) *uuid.UUID {
		var c models.Contact
		if q().Where("tenant_id = ? AND normalized_email = ? AND merged_into_id IS NULL", a.TenantID, profiles.NormalizeEmail(email)).First(&c).Error != nil {
			return nil
		}
		return &c.ID
	}
	at := func(daysAgo int) time.Time { return realNow().AddDate(0, 0, -daysAgo) }
	start := at(dd.Moves[0].DaysAgo)
	deals.Now = func() time.Time { return start }
	amount, cur := dd.Amount, dd.Currency
	in := deals.CreateInput{Title: dd.Title, CompanyID: &acc.ID, Source: deals.SourceManual, MainContactID: personID(dd.Main),
		Patch: deals.Patch{AmountSet: true, Amount: &amount, Currency: &cur}}
	if dd.ExternalRef != "" {
		r := dd.ExternalRef
		in.Patch.ExternalRef = &r
	}
	if len(dd.Competitors) > 0 {
		c := dd.Competitors
		in.Patch.Competitors = &c
	}
	for email, role := range dd.Others {
		if id := personID(email); id != nil {
			in.Committee = append(in.Committee, deals.CommitteeInput{ContactID: *id, Role: role})
		}
	}
	if dd.ExpectedIn != 0 {
		t := realNow().AddDate(0, 0, dd.ExpectedIn)
		in.Patch.Expected = deals.DateField{Set: true, Value: &t}
	}
	if dd.NextStep != "" {
		s := dd.NextStep
		t := realNow().AddDate(0, 0, dd.NextStepIn)
		in.Patch.NextStep, in.Patch.NextStepDate = &s, deals.DateField{Set: true, Value: &t}
	}
	d, _, err := deals.Create(db, a, in)
	if err != nil {
		return err
	}
	if err := q().Model(&models.Deal{}).Where("id = ?", d.ID).Update("created_at", start).Error; err != nil {
		return err
	}
	reasons, _ := deals.LossReasons(db, a.TenantID, false)
	for _, mv := range dd.Moves[1:] {
		when := at(mv.DaysAgo)
		deals.Now = func() time.Time { return when }
		mi := deals.MoveInput{StageID: stageID[mv.Stage], OverrideReason: mv.Override}
		switch mv.Stage {
		case "WON":
			day := when
			mi.Patch.CloseDate = deals.DateField{Set: true, Value: &day}
		case "LOST":
			for _, r := range reasons {
				if r.Label == dd.LossReason {
					id := r.ID
					mi.Patch.LossReasonSet, mi.Patch.LossReasonID = true, &id
				}
			}
			note := "Demo record. The competitor offered longer payment terms."
			mi.Patch.LossNote = &note
		}
		if _, err := deals.Move(db, a, d.ID, mi); err != nil {
			return err
		}
	}
	deals.Now = realNow
	if dd.Contract {
		return demoContract(db, a, acc, d, realNow())
	}
	return nil
}

// demoContract adds a demo document with hand-entered terms, as ContractIQ does
// when a file cannot be read, and links it to the won deal.
func demoContract(db *gorm.DB, a deals.Actor, acc models.Account, d *models.Deal, now time.Time) error {
	doc := models.Document{
		Title: "Fleet telematics agreement (demo)", Description: "Demo record. There is no file behind this document.",
		DocumentType: "contract", Category: "legal", FilePath: "demo/fleet-telematics-agreement-demo.pdf", FileName: "fleet-telematics-agreement-demo.pdf",
		FileType: "pdf", VisibilityLevel: "public", Status: "active", Version: 1, OwnerID: a.UserID, CreatedByID: a.UserID,
	}
	doc.TenantID = a.TenantID
	if err := db.Session(&gorm.Session{NewDB: true}).Create(&doc).Error; err != nil {
		return err
	}
	svc := contracts.NewService(nil, nil, nil, "") // no AI: the terms are entered by hand
	svc.Deals = deals.Access{}
	svc.Now = func() time.Time { return now }
	ref := d.ID
	c, err := svc.Create(db, a.Actor, contracts.CreateInput{DocumentID: doc.ID, AccountID: acc.ID, DealRef: &ref, Title: "Fleet telematics agreement (demo)"})
	if err != nil {
		return err
	}
	start := now.AddDate(0, 0, -7)
	for _, t := range []contracts.AddTermInput{
		{Key: "start_date", Value: start.Format("2006-01-02")},
		{Key: "term_length", Value: "24 months"},
		{Key: "renewal_type", Value: "MANUAL"},
		{Key: "notice_period", Value: "90 days"},
		{Key: "contract_value", Value: "USD 85000"},
	} {
		if _, err := svc.AddTerm(db, a.Actor, c.ID, t); err != nil {
			return err
		}
	}
	return nil
}
