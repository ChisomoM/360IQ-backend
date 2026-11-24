package profiles

// Demo data for ProfileIQ. This is the one file to edit or replace when the
// real list of companies is available: change the demoCompanies and demoPeople
// tables below and nothing else.
//
// Only Mukuba Copper and Bwalya Mwansa come from the brief. Everything else is
// clearly fictional and uses example.com domains and 0970000xxx phone numbers.
// The seed runs for the default tenant in development and staging only (see
// main.go) and is idempotent: records are matched by normalised name or email.

import (
	"time"

	"backend/models"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

type demoCompany struct {
	Name, Domain, Industry, SizeBand, Province, District, Stage, Background string
	Aliases                                                                 []string
	Parent                                                                  string // name of another demo company
	AISuggestedSize                                                         string // shown as an AI suggestion, not applied when SizeBand is set
}

type demoPerson struct {
	First, Last, Title, Seniority, BuyingRole, Email, Phone, Channel, Company string
	Needs                                                                     string
	Interests                                                                 []string
	// Former: a past employer, shown as an ended link (job change history)
	FormerCompany, FormerTitle string
}

var demoCompanies = []demoCompany{
	{Name: "Mukuba Copper Ltd", Aliases: []string{"Mukuba Copper"}, Domain: "mukubacopper.example.com", Industry: "Mining", SizeBand: "1000+", Province: "Copperbelt", District: "Kitwe", Stage: "CUSTOMER",
		Background: "Demo record. Open-pit and underground copper operations; evaluates new suppliers twice a year."},
	{Name: "Kafue Sample Foods Ltd", Domain: "kafuefoods.example.com", Industry: "Food and beverage", SizeBand: "201-500", Province: "Lusaka", District: "Chilanga", Stage: "PROSPECT",
		Background: "Demo record. Packaged foods distributor.", AISuggestedSize: "51-200"},
	{Name: "Zambezi Demo Logistics Plc", Domain: "zambezilogistics.example.com", Industry: "Transport and logistics", SizeBand: "501-1000", Province: "Lusaka", District: "Lusaka", Stage: "CUSTOMER",
		Background: "Demo record. Regional haulage and warehousing."},
	{Name: "Luangwa Example Tourism Ltd", Domain: "luangwatourism.example.com", Industry: "Hospitality", SizeBand: "51-200", Province: "Eastern", District: "Mfuwe", Stage: "LEAD",
		Background: "Demo record. Safari lodges."},
	{Name: "Chambeshi Sample Agro Ltd", Domain: "chambeshiagro.example.com", Industry: "Agriculture", SizeBand: "51-200", Province: "Northern", District: "Kasama", Stage: "PROSPECT",
		Background: "Demo record. Out-grower maize and soya programme."},
	{Name: "Kariba Demo Energy Ltd", Domain: "karibaenergy.example.com", Industry: "Energy", SizeBand: "201-500", Province: "Southern", District: "Siavonga", Stage: "LEAD",
		Background: "Demo record. Small hydro and solar installer."},
	{Name: "Ndola Example Cement Plc", Domain: "ndolacement.example.com", Industry: "Manufacturing", SizeBand: "501-1000", Province: "Copperbelt", District: "Ndola", Stage: "CHURNED",
		Background: "Demo record. Cement and building materials."},
	{Name: "Mukuba Copper Services Ltd", Domain: "services.mukubacopper.example.com", Industry: "Mining services", SizeBand: "51-200", Province: "Copperbelt", District: "Kitwe", Stage: "PROSPECT",
		Parent: "Mukuba Copper Ltd", Background: "Demo record. In-house contractor arm of Mukuba Copper."},
}

var demoPeople = []demoPerson{
	{First: "Bwalya", Last: "Mwansa", Title: "Head of Procurement", Seniority: "DIRECTOR", BuyingRole: "DECISION_MAKER", Email: "bwalya.mwansa@mukubacopper.example.com", Phone: "0970000101", Channel: "PHONE", Company: "Mukuba Copper Ltd",
		Needs: "Wants a single supplier for site safety equipment.", Interests: []string{"Safety equipment", "Supplier consolidation"}},
	{First: "Chanda", Last: "Example", Title: "Operations Manager", Seniority: "MANAGER", BuyingRole: "INFLUENCER", Email: "chanda.example@mukubacopper.example.com", Phone: "0970000102", Channel: "EMAIL", Company: "Mukuba Copper Ltd"},
	{First: "Mutale", Last: "Demo", Title: "Finance Director", Seniority: "C_LEVEL", BuyingRole: "DECISION_MAKER", Email: "mutale.demo@kafuefoods.example.com", Phone: "0970000103", Channel: "EMAIL", Company: "Kafue Sample Foods Ltd",
		Interests: []string{"Cost reduction"}},
	{First: "Namukolo", Last: "Sample", Title: "Procurement Officer", Seniority: "STAFF", BuyingRole: "PROCUREMENT", Email: "namukolo.sample@kafuefoods.example.com", Phone: "0970000104", Channel: "WHATSAPP", Company: "Kafue Sample Foods Ltd"},
	{First: "Kondwani", Last: "Test", Title: "Fleet Manager", Seniority: "MANAGER", BuyingRole: "CHAMPION", Email: "kondwani.test@zambezilogistics.example.com", Phone: "0970000105", Channel: "PHONE", Company: "Zambezi Demo Logistics Plc",
		Needs: "Needs telematics for 40 trucks before the dry season."},
	{First: "Thandiwe", Last: "Placeholder", Title: "Managing Director", Seniority: "C_LEVEL", BuyingRole: "DECISION_MAKER", Email: "thandiwe.placeholder@luangwatourism.example.com", Phone: "0970000106", Channel: "EMAIL", Company: "Luangwa Example Tourism Ltd"},
	{First: "Mwila", Last: "Fictional", Title: "Farm Manager", Seniority: "MANAGER", BuyingRole: "USER", Email: "mwila.fictional@chambeshiagro.example.com", Phone: "0970000107", Channel: "SMS", Company: "Chambeshi Sample Agro Ltd"},
	{First: "Lubuto", Last: "Imaginary", Title: "Technical Lead", Seniority: "DIRECTOR", BuyingRole: "INFLUENCER", Email: "lubuto.imaginary@karibaenergy.example.com", Phone: "0970000108", Channel: "EMAIL", Company: "Kariba Demo Energy Ltd"},
	{First: "Natasha", Last: "Mock", Title: "Plant Manager", Seniority: "DIRECTOR", BuyingRole: "BLOCKER", Email: "natasha.mock@ndolacement.example.com", Phone: "0970000109", Channel: "PHONE", Company: "Ndola Example Cement Plc"},
	// a job change: now at Mukuba Copper Services, previously at Zambezi Demo Logistics
	{First: "Sepiso", Last: "Moved", Title: "Contracts Manager", Seniority: "MANAGER", BuyingRole: "INFLUENCER", Email: "sepiso.moved@services.mukubacopper.example.com", Phone: "0970000110", Channel: "EMAIL", Company: "Mukuba Copper Services Ltd",
		FormerCompany: "Zambezi Demo Logistics Plc", FormerTitle: "Logistics Planner"},
}

// SeedDemo creates the demo companies and people for one tenant. It never
// overwrites existing records.
func SeedDemo(db *gorm.DB, tenantID string, logger *zap.SugaredLogger) error {
	actor := Actor{TenantID: tenantID, CanSeeSensitive: true}
	src := SourceInput{Type: SourceImport, Status: StatusConfirmed}
	ids := map[string]uuid.UUID{}
	created := 0

	for _, c := range demoCompanies {
		var existing models.Account
		err := clean(db).Where("tenant_id = ? AND normalized_name = ?", tenantID, NormalizeCompanyName(c.Name)).First(&existing).Error
		if err == nil {
			ids[c.Name] = existing.ID
			continue
		}
		in := CompanyInput{
			Name: c.Name, Domain: c.Domain, Website: "https://" + c.Domain, Industry: c.Industry, SizeBand: c.SizeBand,
			Province: c.Province, District: c.District, Country: "Zambia", LifecycleStage: c.Stage, BackgroundNotes: c.Background, Aliases: c.Aliases,
			Sites: []Site{{Name: "Head office", District: c.District, Province: c.Province, Country: "Zambia"}},
		}
		if p, ok := ids[c.Parent]; ok && c.Parent != "" {
			in.ParentID = &p
		}
		res, err := CreateCompany(db, actor, in, CreateOptions{ConfirmCreate: true, Source: src})
		if err != nil {
			return err
		}
		ids[c.Name] = res.ID
		created++
		if c.AISuggestedSize != "" {
			// an AI suggestion that disagrees with the confirmed value: kept, not applied
			if _, err := SaveFieldValue(db, actor, EntityCompany, res.ID, "size_band", c.AISuggestedSize,
				SourceInput{Type: SourceResearch, Status: StatusAISuggested, Confidence: 0.55}); err != nil {
				return err
			}
		}
	}

	for _, p := range demoPeople {
		var n int64
		clean(db).Model(&models.Contact{}).Where("tenant_id = ? AND normalized_email = ?", tenantID, NormalizeEmail(p.Email)).Count(&n)
		if n > 0 {
			continue
		}
		cid := ids[p.Company]
		in := PersonInput{
			FirstName: p.First, LastName: p.Last, Title: p.Title, Seniority: p.Seniority, BuyingRole: p.BuyingRole,
			Email: p.Email, Phone: p.Phone, PreferredChannel: p.Channel, ConsentStatus: "GRANTED", StatedNeeds: p.Needs, Interests: p.Interests,
		}
		if p.FormerCompany != "" {
			// start at the former company, then move: gives a real ended link
			fid := ids[p.FormerCompany]
			start := time.Now().AddDate(-3, 0, 0)
			in.CompanyID, in.StartDate = &fid, &start
			in.Title = p.FormerTitle
			res, err := CreatePerson(db, actor, in, CreateOptions{ConfirmCreate: true, Source: src})
			if err != nil {
				return err
			}
			moved := time.Now().AddDate(-1, 0, 0)
			if _, err := ChangeJob(db, actor, ChangeJobInput{ContactID: res.ID, NewCompanyID: cid, Title: p.Title, StartDate: &moved}); err != nil {
				return err
			}
			created++
			continue
		}
		if cid != uuid.Nil {
			in.CompanyID = &cid
		}
		res, err := CreatePerson(db, actor, in, CreateOptions{ConfirmCreate: true, Source: src})
		if err != nil {
			return err
		}
		created++
		if p.Needs != "" && cid != uuid.Nil {
			if _, err := addInteractionTx(db, actor, InteractionInput{ContactID: &res.ID, AccountID: &cid, Kind: "NOTE", Summary: "Initial discovery call. " + p.Needs, SourceType: SourceImport,
				OccurredAt: time.Now().AddDate(0, 0, -14)}); err != nil {
				return err
			}
		}
	}
	if logger != nil {
		logger.Infof("ProfileIQ demo seed: %d records created for tenant %s", created, tenantID)
	}
	return nil
}
