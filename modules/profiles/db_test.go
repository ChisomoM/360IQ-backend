package profiles_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"backend/internal/testdb"
	"backend/models"
	"backend/modules/profiles"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

const tenantA = "tenant-a"
const tenantB = "tenant-b"

func setup(t *testing.T) *gorm.DB {
	t.Helper()
	db := testdb.New(t)
	if err := profiles.Migrate(db, nil); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

func actorFor(t *testing.T, db *gorm.DB, tenant string, sensitive bool) profiles.Actor {
	t.Helper()
	role := "user"
	if sensitive {
		role = "super_admin"
	}
	u := testdb.User(t, db, tenant, role)
	return profiles.Actor{UserID: u.ID, TenantID: tenant, CanSeeSensitive: sensitive, User: &u}
}

func mkCompany(t *testing.T, db *gorm.DB, a profiles.Actor, name, domain string) uuid.UUID {
	t.Helper()
	res, err := profiles.CreateCompany(db, a, profiles.CompanyInput{Name: name, Domain: domain}, profiles.CreateOptions{ConfirmCreate: true})
	if err != nil {
		t.Fatalf("create company %s: %v", name, err)
	}
	return res.ID
}

func mkPerson(t *testing.T, db *gorm.DB, a profiles.Actor, first, last, email, phone string, company *uuid.UUID) uuid.UUID {
	t.Helper()
	res, err := profiles.CreatePerson(db, a, profiles.PersonInput{FirstName: first, LastName: last, Email: email, Phone: phone, CompanyID: company}, profiles.CreateOptions{ConfirmCreate: true})
	if err != nil {
		t.Fatalf("create person %s %s: %v", first, last, err)
	}
	if res.Outcome != profiles.OutcomeCreated {
		t.Fatalf("expected created, got %s", res.Outcome)
	}
	return res.ID
}

func count(t *testing.T, db *gorm.DB, model interface{}, where string, args ...interface{}) int64 {
	t.Helper()
	var n int64
	if err := db.Model(model).Where(where, args...).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

// dump captures every row (including soft-deleted) of the tables a merge touches.
func dump(t *testing.T, db *gorm.DB, tenant string) string {
	t.Helper()
	var sb strings.Builder
	for _, table := range []string{"contacts", "accounts", "person_company_links", "profile_interactions", "profile_field_values", "company_documents", "business_units"} {
		var js string
		if err := db.Raw(fmt.Sprintf("SELECT COALESCE(jsonb_agg(to_jsonb(x) ORDER BY id), '[]'::jsonb)::text FROM %s x WHERE tenant_id = ?", table), tenant).Scan(&js).Error; err != nil {
			t.Fatal(err)
		}
		sb.WriteString(table + ":" + js + "\n")
	}
	return sb.String()
}

func mustPage(t *testing.T, p *profiles.Page, err error) []map[string]interface{} {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(p.Items)
	var out []map[string]interface{}
	_ = json.Unmarshal(b, &out)
	return out
}

// ---------------------------------------------------------------- duplicates

func TestStrongMatchByEmailLinksExisting(t *testing.T) {
	db := setup(t)
	a := actorFor(t, db, tenantA, true)
	id := mkPerson(t, db, a, "Bwalya", "Mwansa", "Bwalya.Mwansa@Mukuba.example.com", "", nil)

	res, err := profiles.CreatePerson(db, a, profiles.PersonInput{FirstName: "B.", LastName: "Mwansa-Phiri", Email: " bwalya.mwansa@mukuba.EXAMPLE.com ", Title: "Head of Procurement"}, profiles.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != profiles.OutcomeLinked || res.ID != id {
		t.Fatalf("expected link to existing, got %s %v", res.Outcome, res.ID)
	}
	if n := count(t, db, &models.Contact{}, "tenant_id = ?", tenantA); n != 1 {
		t.Fatalf("expected 1 contact, got %d", n)
	}
	var c models.Contact
	db.First(&c, "id = ?", id)
	if c.JobTitle != "Head of Procurement" {
		t.Fatalf("an empty field should be filled from the incoming data, got %q", c.JobTitle)
	}
	if c.FirstName != "Bwalya" {
		t.Fatalf("existing name must not be overwritten when auto-linking, got %q", c.FirstName)
	}
}

func TestStrongMatchByPhoneInAnyZambianFormat(t *testing.T) {
	db := setup(t)
	a := actorFor(t, db, tenantA, true)
	id := mkPerson(t, db, a, "Chanda", "Phiri", "", "0977123456", nil)
	for _, phone := range []string{"260977123456", "+260 977 123 456", "977 123 456"} {
		res, err := profiles.CreatePerson(db, a, profiles.PersonInput{FirstName: "Chanda", LastName: "Phiri", Phone: phone}, profiles.CreateOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if res.Outcome != profiles.OutcomeLinked || res.ID != id {
			t.Fatalf("phone %q: expected link, got %s", phone, res.Outcome)
		}
	}
	if n := count(t, db, &models.Contact{}, "tenant_id = ?", tenantA); n != 1 {
		t.Fatalf("expected 1 contact, got %d", n)
	}
}

func TestSharedPhoneDifferentNamesIsPossibleNotStrong(t *testing.T) {
	db := setup(t)
	a := actorFor(t, db, tenantA, true)
	mukuba := mkCompany(t, db, a, "Mukuba Copper", "mukuba.example.com")
	id := mkPerson(t, db, a, "Bwalya", "Mwansa", "", "0977123456", &mukuba)

	res, err := profiles.CreatePerson(db, a, profiles.PersonInput{FirstName: "Chanda", LastName: "Phiri", Phone: "+260 977 123 456"}, profiles.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != profiles.OutcomePossible {
		t.Fatalf("a shared phone with clearly different names must be possible, got %s", res.Outcome)
	}
	if got := res.Match.Candidates[0]; got.ID != id || got.Level != profiles.MatchPossible {
		t.Fatalf("unexpected candidate %+v", got)
	}
	if want := "Possible duplicate of Bwalya Mwansa, Mukuba Copper."; res.Match.Candidates[0].Label != want {
		t.Fatalf("label = %q, want %q", res.Match.Candidates[0].Label, want)
	}
	if n := count(t, db, &models.Contact{}, "tenant_id = ?", tenantA); n != 1 {
		t.Fatalf("nothing may be created before confirmation, got %d contacts", n)
	}
	res, err = profiles.CreatePerson(db, a, profiles.PersonInput{FirstName: "Chanda", LastName: "Phiri", Phone: "+260 977 123 456"}, profiles.CreateOptions{ConfirmCreate: true})
	if err != nil || res.Outcome != profiles.OutcomeCreated {
		t.Fatalf("create anyway failed: %v %+v", err, res)
	}
	if n := count(t, db, &models.Contact{}, "tenant_id = ?", tenantA); n != 2 {
		t.Fatalf("expected 2 contacts, got %d", n)
	}
}

func TestSimilarNameIsPossibleAndNeedsConfirmation(t *testing.T) {
	db := setup(t)
	a := actorFor(t, db, tenantA, true)
	mkPerson(t, db, a, "Bwalya", "Mwansa", "bwalya@mukuba.example.com", "", nil)
	res, err := profiles.CreatePerson(db, a, profiles.PersonInput{FirstName: "Bwalia", LastName: "Mwansa", Email: "other@example.com"}, profiles.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != profiles.OutcomePossible || len(res.Match.Candidates) != 1 {
		t.Fatalf("expected possible duplicate, got %+v", res)
	}
	// an unrelated person is simply created
	res, err = profiles.CreatePerson(db, a, profiles.PersonInput{FirstName: "Natasha", LastName: "Zulu", Email: "nz@example.com"}, profiles.CreateOptions{})
	if err != nil || res.Outcome != profiles.OutcomeCreated {
		t.Fatalf("expected created: %v %+v", err, res)
	}
}

func TestCompanyDomainStrongMatchAndFreeMailIgnored(t *testing.T) {
	db := setup(t)
	a := actorFor(t, db, tenantA, true)
	id := mkCompany(t, db, a, "Mukuba Copper Ltd", "mukuba.example.com")

	res, err := profiles.CreateCompany(db, a, profiles.CompanyInput{Name: "Mukuba Cu Mining", Website: "https://www.Mukuba.example.com/about", Industry: "Mining"}, profiles.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != profiles.OutcomeLinked || res.ID != id {
		t.Fatalf("same domain must auto-link, got %s", res.Outcome)
	}
	var co models.Account
	db.First(&co, "id = ?", id)
	if co.Industry != "Mining" || co.Name != "Mukuba Copper Ltd" {
		t.Fatalf("fill blanks only: %+v", co)
	}

	// free-mail addresses say nothing about the company
	r1, err := profiles.CreateCompany(db, a, profiles.CompanyInput{Name: "Alpha Traders", Email: "alpha@gmail.com"}, profiles.CreateOptions{})
	if err != nil || r1.Outcome != profiles.OutcomeCreated {
		t.Fatalf("%v %+v", err, r1)
	}
	r2, err := profiles.CreateCompany(db, a, profiles.CompanyInput{Name: "Zenith Farms", Email: "zenith@gmail.com"}, profiles.CreateOptions{})
	if err != nil || r2.Outcome != profiles.OutcomeCreated {
		t.Fatalf("gmail addresses must not link two companies: %v %+v", err, r2)
	}
	var alpha models.Account
	db.First(&alpha, "id = ?", r1.ID)
	if alpha.Domain != "" {
		t.Fatalf("gmail must not become a company domain, got %q", alpha.Domain)
	}
}

func TestCompanySuffixVariantsArePossibleDuplicates(t *testing.T) {
	db := setup(t)
	a := actorFor(t, db, tenantA, true)
	mkCompany(t, db, a, "Mukuba Copper Ltd", "")
	for _, name := range []string{"Mukuba Copper Limited", "MUKUBA COPPER", "Mukuba Copper Plc."} {
		res, err := profiles.CreateCompany(db, a, profiles.CompanyInput{Name: name}, profiles.CreateOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if res.Outcome != profiles.OutcomePossible {
			t.Fatalf("%q: expected possible duplicate, got %s", name, res.Outcome)
		}
	}
}

func TestConcurrentCreatesDoNotDuplicate(t *testing.T) {
	db := setup(t)
	a := actorFor(t, db, tenantA, true)
	const n = 12
	run := func(fn func(i int) (*profiles.CreateResult, error)) map[string]int {
		var wg sync.WaitGroup
		var mu sync.Mutex
		outcomes := map[string]int{}
		for i := 0; i < n; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				res, err := fn(i)
				mu.Lock()
				defer mu.Unlock()
				if err != nil {
					outcomes["error:"+err.Error()]++
					return
				}
				outcomes[res.Outcome]++
			}(i)
		}
		wg.Wait()
		return outcomes
	}

	// same email, different spellings of the name
	out := run(func(i int) (*profiles.CreateResult, error) {
		return profiles.CreatePerson(db, a, profiles.PersonInput{FirstName: []string{"Chanda", "C."}[i%2], LastName: "Same", Email: "same@example.com"}, profiles.CreateOptions{})
	})
	if out[profiles.OutcomeCreated] != 1 || out[profiles.OutcomeLinked] != n-1 {
		t.Fatalf("person by email: %v", out)
	}
	if c := count(t, db, &models.Contact{}, "tenant_id = ? AND normalized_email = ?", tenantA, "same@example.com"); c != 1 {
		t.Fatalf("expected 1 contact with that email, got %d", c)
	}

	// same name, no contact details: one created, the rest see a possible duplicate
	out = run(func(i int) (*profiles.CreateResult, error) {
		return profiles.CreatePerson(db, a, profiles.PersonInput{FirstName: "Mwila", LastName: "Nameonly"}, profiles.CreateOptions{})
	})
	if out[profiles.OutcomeCreated] != 1 || out[profiles.OutcomePossible] != n-1 {
		t.Fatalf("person by name: %v", out)
	}
	if c := count(t, db, &models.Contact{}, "tenant_id = ? AND normalized_name = ?", tenantA, "mwila nameonly"); c != 1 {
		t.Fatalf("expected 1 contact named Mwila Nameonly, got %d", c)
	}

	// same domain
	out = run(func(i int) (*profiles.CreateResult, error) {
		return profiles.CreateCompany(db, a, profiles.CompanyInput{Name: fmt.Sprintf("Company %c Ltd", 'A'+i), Domain: "race.example.com"}, profiles.CreateOptions{})
	})
	if out[profiles.OutcomeCreated] != 1 || out[profiles.OutcomeLinked] != n-1 {
		t.Fatalf("company by domain: %v", out)
	}
	if c := count(t, db, &models.Account{}, "tenant_id = ? AND domain = ?", tenantA, "race.example.com"); c != 1 {
		t.Fatalf("expected 1 company, got %d", c)
	}
}

// ---------------------------------------------------------------- links

func TestPersonCanHaveSeveralActiveLinks(t *testing.T) {
	db := setup(t)
	a := actorFor(t, db, tenantA, true)
	c1, c2 := mkCompany(t, db, a, "Alpha Ltd", ""), mkCompany(t, db, a, "Beta Ltd", "")
	p := mkPerson(t, db, a, "Mutale", "Demo", "m@example.com", "", &c1)
	if _, err := profiles.AddLink(db, a, profiles.LinkInput{ContactID: p, AccountID: c2, Title: "Board member"}); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, &models.PersonCompanyLink{}, "contact_id = ? AND end_date IS NULL", p); n != 2 {
		t.Fatalf("expected 2 active links, got %d", n)
	}
	if n := count(t, db, &models.PersonCompanyLink{}, "contact_id = ? AND end_date IS NULL AND is_primary", p); n != 1 {
		t.Fatalf("exactly one primary link expected, got %d", n)
	}
	if _, err := profiles.AddLink(db, a, profiles.LinkInput{ContactID: p, AccountID: c2}); err == nil || !errors.Is(err, profiles.ErrInvalid) {
		t.Fatalf("a second active link to the same company must be refused, got %v", err)
	}
}

func TestJobChangeEndsOldStartsNewAndBothCompaniesKeepTheConnection(t *testing.T) {
	db := setup(t)
	a := actorFor(t, db, tenantA, true)
	old, nw := mkCompany(t, db, a, "Old Co Ltd", ""), mkCompany(t, db, a, "New Co Ltd", "")
	p := mkPerson(t, db, a, "Sepiso", "Moved", "s@example.com", "", &old)
	start := time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)
	if _, err := profiles.ChangeJob(db, a, profiles.ChangeJobInput{ContactID: p, NewCompanyID: nw, Title: "Director", StartDate: &start}); err != nil {
		t.Fatal(err)
	}
	var oldLink, newLink models.PersonCompanyLink
	db.First(&oldLink, "contact_id = ? AND account_id = ?", p, old)
	db.First(&newLink, "contact_id = ? AND account_id = ?", p, nw)
	if oldLink.EndDate == nil || !oldLink.EndDate.Equal(start) || oldLink.IsPrimary {
		t.Fatalf("old link must end on the change date: %+v", oldLink)
	}
	if newLink.EndDate != nil || !newLink.IsPrimary || newLink.Title != "Director" {
		t.Fatalf("new link must be active and primary: %+v", newLink)
	}
	var c models.Contact
	db.First(&c, "id = ?", p)
	if c.AccountID == nil || *c.AccountID != nw || c.JobTitle != "Director" {
		t.Fatalf("legacy pointer and title must follow: %+v", c)
	}
	for name, co := range map[string]uuid.UUID{"old": old, "new": nw} {
		links, err := profiles.CompanyLinks(db, a, co, false)
		if err != nil || len(links) != 1 || links[0].PersonID != p.String() {
			t.Fatalf("%s company must keep the connection: %v %+v", name, err, links)
		}
		tl, err := profiles.Timeline(db, a, profiles.EntityCompany, co, 1, 20)
		items := mustPage(t, tl, err)
		found := false
		for _, it := range items {
			if it["kind"] == "JOB_CHANGE" {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s company timeline must show the job change: %v", name, items)
		}
	}
	if cur, _ := profiles.CompanyLinks(db, a, old, true); len(cur) != 0 {
		t.Fatalf("the old company has no current people, got %d", len(cur))
	}
	if cur, _ := profiles.CompanyLinks(db, a, nw, true); len(cur) != 1 {
		t.Fatalf("the new company has the person as current, got %d", len(cur))
	}
}

func TestJobChangeIsTransactional(t *testing.T) {
	db := setup(t)
	a := actorFor(t, db, tenantA, true)
	c1, c2 := mkCompany(t, db, a, "Alpha Ltd", ""), mkCompany(t, db, a, "Beta Ltd", "")
	p := mkPerson(t, db, a, "Mutale", "Demo", "m@example.com", "", &c1)
	if _, err := profiles.AddLink(db, a, profiles.LinkInput{ContactID: p, AccountID: c2}); err != nil {
		t.Fatal(err)
	}
	before := dump(t, db, tenantA)
	// The old link is ended first, then starting the link at Beta fails because
	// the person is already active there: the ending must roll back.
	if _, err := profiles.ChangeJob(db, a, profiles.ChangeJobInput{ContactID: p, NewCompanyID: c2}); err == nil {
		t.Fatal("expected failure")
	}
	if after := dump(t, db, tenantA); after != before {
		t.Fatal("a failed job change must leave everything untouched")
	}
	// unknown company
	if _, err := profiles.ChangeJob(db, a, profiles.ChangeJobInput{ContactID: p, NewCompanyID: uuid.New()}); !errors.Is(err, profiles.ErrNotFound) {
		t.Fatalf("expected not found, got %v", err)
	}
	if after := dump(t, db, tenantA); after != before {
		t.Fatal("a failed job change must leave everything untouched")
	}
}

// ---------------------------------------------------------------- provenance

func TestConfirmedValueBeatsAISuggestion(t *testing.T) {
	db := setup(t)
	a := actorFor(t, db, tenantA, true)
	p := mkPerson(t, db, a, "Kondwani", "Test", "k@example.com", "", nil)
	if _, err := profiles.UpdatePerson(db, a, p, profiles.UpdatePersonInput{Fields: map[string]string{"title": "Fleet Manager"}}); err != nil {
		t.Fatal(err)
	}
	r, err := profiles.SaveFieldValue(db, a, profiles.EntityPerson, p, "title", "Director of Fleet", profiles.SourceInput{Type: profiles.SourceResearch, Status: profiles.StatusAISuggested, Confidence: 0.95})
	if err != nil || r.Applied {
		t.Fatalf("a suggestion must not overwrite a confirmed value: %v %+v", err, r)
	}
	var c models.Contact
	db.First(&c, "id = ?", p)
	if c.JobTitle != "Fleet Manager" {
		t.Fatalf("title changed to %q", c.JobTitle)
	}
	sources, err := profiles.FieldSources(db, a, profiles.EntityPerson, p)
	if err != nil {
		t.Fatal(err)
	}
	var kept, current int
	for _, s := range sources {
		if s.Field == "title" && s.Value == "Director of Fleet" && s.Status == profiles.StatusAISuggested && !s.IsCurrent {
			kept++
		}
		if s.Field == "title" && s.IsCurrent {
			current++
		}
	}
	if kept != 1 || current != 1 {
		t.Fatalf("suggestion must be kept (not current), exactly one current value: kept=%d current=%d %+v", kept, current, sources)
	}

	// an AI suggestion fills an empty field and is labelled as such
	r, err = profiles.SaveFieldValue(db, a, profiles.EntityPerson, p, "department", "Logistics", profiles.SourceInput{Type: profiles.SourceCard, Status: profiles.StatusAISuggested, Confidence: 0.7})
	if err != nil || !r.Applied {
		t.Fatalf("suggestion should fill an empty field: %v %+v", err, r)
	}
	// a person's own edit then wins over it
	if _, err := profiles.UpdatePerson(db, a, p, profiles.UpdatePersonInput{Fields: map[string]string{"department": "Operations"}}); err != nil {
		t.Fatal(err)
	}
	db.First(&c, "id = ?", p)
	if c.Department != "Operations" {
		t.Fatalf("confirmed edit must replace the suggestion, got %q", c.Department)
	}
	if n := count(t, db, &models.ProfileFieldValue{}, "entity_id = ? AND field = 'department' AND is_current", p); n != 1 {
		t.Fatalf("one current department value expected, got %d", n)
	}

	// confirming the stored suggestion promotes it
	if err := profiles.ConfirmFieldValue(db, a, uuid.MustParse(r.SourceID.String())); err != nil {
		t.Fatal(err)
	}
	db.First(&c, "id = ?", p)
	if c.Department != "Logistics" {
		t.Fatalf("confirmed suggestion must be applied, got %q", c.Department)
	}
	var row models.ProfileFieldValue
	db.First(&row, "id = ?", r.SourceID)
	if row.Status != profiles.StatusConfirmed || !row.IsCurrent {
		t.Fatalf("row must now be confirmed and current: %+v", row)
	}
	if n := count(t, db, &models.ProfileFieldValue{}, "entity_id = ? AND field = 'department' AND is_current", p); n != 1 {
		t.Fatalf("one current department value expected, got %d", n)
	}
}

func TestEveryFieldHasProvenanceAndAutoLinkKeepsAlternatives(t *testing.T) {
	db := setup(t)
	a := actorFor(t, db, tenantA, true)
	res, err := profiles.CreatePerson(db, a, profiles.PersonInput{FirstName: "Bwalya", LastName: "Mwansa", Email: "bw@example.com", Title: "Head of Procurement", Phone: "0977123456"},
		profiles.CreateOptions{Source: profiles.SourceInput{Type: profiles.SourceCard, Ref: "card-1"}})
	if err != nil {
		t.Fatal(err)
	}
	sources, _ := profiles.FieldSources(db, a, profiles.EntityPerson, res.ID)
	have := map[string]profiles.FieldSourceDTO{}
	for _, s := range sources {
		if s.IsCurrent {
			have[s.Field] = s
		}
	}
	for _, f := range []string{"first_name", "last_name", "email", "title", "phone"} {
		s, ok := have[f]
		if !ok || s.SourceType != profiles.SourceCard || s.SourceRef != "card-1" || s.Status != profiles.StatusConfirmed || s.AddedBy == "" || s.AddedAt.IsZero() || s.Confidence != 1 {
			t.Fatalf("field %s lacks full provenance: %+v", f, s)
		}
	}
	// an incoming form with a different title for the same person (matched on email) is kept as an alternative
	res2, err := profiles.CreatePerson(db, a, profiles.PersonInput{FirstName: "Bwalya", LastName: "Mwansa", Email: "bw@example.com", Title: "Director"},
		profiles.CreateOptions{Source: profiles.SourceInput{Type: profiles.SourceForm, Status: profiles.StatusAISuggested, Confidence: 0.6}})
	if err != nil || res2.Outcome != profiles.OutcomeLinked {
		t.Fatalf("%v %+v", err, res2)
	}
	var c models.Contact
	db.First(&c, "id = ?", res.ID)
	if c.JobTitle != "Head of Procurement" {
		t.Fatalf("existing value must stay, got %q", c.JobTitle)
	}
	if n := count(t, db, &models.ProfileFieldValue{}, "entity_id = ? AND field = 'title' AND value = 'Director' AND NOT is_current", res.ID); n != 1 {
		t.Fatalf("alternative must be stored, got %d", n)
	}
}

// ---------------------------------------------------------------- merge

func TestMergePeopleAndUndoRestoresEverythingExactly(t *testing.T) {
	db := setup(t)
	a := actorFor(t, db, tenantA, true)
	alpha, beta := mkCompany(t, db, a, "Alpha Ltd", ""), mkCompany(t, db, a, "Beta Ltd", "")
	s := mkPerson(t, db, a, "Bwalya", "Mwansa", "bwalya@alpha.example.com", "", &alpha)
	m := mkPerson(t, db, a, "Bwalya", "Mwansa", "b.mwansa@beta.example.com", "0977123456", &beta)
	if _, err := profiles.AddLink(db, a, profiles.LinkInput{ContactID: m, AccountID: alpha}); err != nil { // duplicate of S's active link
		t.Fatal(err)
	}
	if _, err := profiles.UpdatePerson(db, a, s, profiles.UpdatePersonInput{Fields: map[string]string{"notes": "S note", "title": "Head of Procurement"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := profiles.UpdatePerson(db, a, m, profiles.UpdatePersonInput{Fields: map[string]string{"notes": "M note", "department": "Procurement", "title": "Buyer"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := profiles.AddInteraction(db, a, profiles.InteractionInput{ContactID: &m, Kind: "CALL", Summary: "Called about tender"}); err != nil {
		t.Fatal(err)
	}
	if _, err := profiles.AddInteraction(db, a, profiles.InteractionInput{ContactID: &s, Kind: "NOTE", Summary: "Met at expo"}); err != nil {
		t.Fatal(err)
	}
	bu := models.BusinessUnit{TenantID: tenantA, AccountID: beta, Name: "Procurement", HeadContactID: &m}
	if err := db.Create(&bu).Error; err != nil {
		t.Fatal(err)
	}
	before := dump(t, db, tenantA)

	dto, err := profiles.MergePeople(db, a, s, m)
	if err != nil {
		t.Fatal(err)
	}
	if dto.Status != profiles.MergeStatusMerged {
		t.Fatalf("status %s", dto.Status)
	}
	var merged, survivor models.Contact
	if err := db.Unscoped().First(&merged, "id = ?", m).Error; err != nil {
		t.Fatal(err)
	}
	db.First(&survivor, "id = ?", s)
	if !merged.DeletedAt.Valid || merged.MergedIntoID == nil || *merged.MergedIntoID != s {
		t.Fatalf("merged record must be tombstoned: %+v", merged)
	}
	if survivor.Department != "Procurement" || survivor.JobTitle != "Head of Procurement" || survivor.Phone != "0977123456" {
		t.Fatalf("survivor keeps its values and takes blanks from the merged record: %+v", survivor)
	}
	if !strings.Contains(survivor.Notes, "S note") || !strings.Contains(survivor.Notes, "M note") {
		t.Fatalf("notes combined, got %q", survivor.Notes)
	}
	if n := count(t, db, &models.PersonCompanyLink{}, "contact_id = ? AND end_date IS NULL", s); n != 2 {
		t.Fatalf("survivor should be active at alpha and beta once each, got %d", n)
	}
	if n := count(t, db, &models.PersonCompanyLink{}, "contact_id = ? AND end_date IS NULL AND is_primary", s); n != 1 {
		t.Fatalf("one primary link, got %d", n)
	}
	if n := count(t, db, &models.ProfileInteraction{}, "contact_id = ? AND kind = 'CALL'", s); n != 1 {
		t.Fatalf("timeline entries move to the survivor, got %d", n)
	}
	if n := count(t, db, &models.ProfileFieldValue{}, "entity_id = ? AND field = 'title' AND is_current", s); n != 1 {
		t.Fatalf("exactly one current title source, got %d", n)
	}
	var bu2 models.BusinessUnit
	db.First(&bu2, "id = ?", bu.ID)
	if bu2.HeadContactID == nil || *bu2.HeadContactID != s {
		t.Fatalf("business unit head moves to the survivor: %+v", bu2.HeadContactID)
	}
	if people, err := profiles.ListPeople(db, a, profiles.PersonFilter{}); err != nil || people.Total != 1 {
		t.Fatalf("merged person is hidden from lists: %v %+v", err, people)
	}
	if _, err := profiles.GetPerson(db, a, m); !errors.Is(err, profiles.ErrNotFound) {
		t.Fatalf("merged person is not readable, got %v", err)
	}

	if _, err := profiles.UndoMerge(db, a, uuid.MustParse(dto.ID)); err != nil {
		t.Fatal(err)
	}
	if after := dump(t, db, tenantA); after != before {
		t.Fatalf("undo must restore every row exactly\nbefore: %s\nafter:  %s", before, after)
	}
	if _, err := profiles.UndoMerge(db, a, uuid.MustParse(dto.ID)); !errors.Is(err, profiles.ErrUnsafeUndo) {
		t.Fatalf("undoing twice must be refused, got %v", err)
	}
}

func TestUndoIsRefusedWhenLaterChangesMakeItUnsafe(t *testing.T) {
	db := setup(t)
	a := actorFor(t, db, tenantA, true)
	alpha, beta := mkCompany(t, db, a, "Alpha Ltd", ""), mkCompany(t, db, a, "Beta Ltd", "")
	newPair := func(tag string) (uuid.UUID, uuid.UUID) {
		s := mkPerson(t, db, a, "Surv"+tag, "Person", "s"+tag+"@example.com", "", &alpha)
		m := mkPerson(t, db, a, "Merged"+tag, "Person", "m"+tag+"@example.com", "", &beta)
		return s, m
	}

	// 1. survivor edited after the merge
	s, m := newPair("one")
	d, err := profiles.MergePeople(db, a, s, m)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := profiles.UpdatePerson(db, a, s, profiles.UpdatePersonInput{Fields: map[string]string{"title": "Changed later"}}); err != nil {
		t.Fatal(err)
	}
	_, err = profiles.UndoMerge(db, a, uuid.MustParse(d.ID))
	if !errors.Is(err, profiles.ErrUnsafeUndo) || !strings.Contains(profiles.UserMessage(err), "edited after the merge") {
		t.Fatalf("expected a clear refusal, got %v", err)
	}

	// 2. a moved link was changed after the merge
	s, m = newPair("two")
	d, err = profiles.MergePeople(db, a, s, m)
	if err != nil {
		t.Fatal(err)
	}
	var moved models.PersonCompanyLink
	db.First(&moved, "contact_id = ? AND account_id = ?", s, beta)
	end := time.Now()
	if _, err := profiles.UpdateLink(db, a, moved.ID, profiles.UpdateLinkInput{EndDate: &end}); err != nil {
		t.Fatal(err)
	}
	_, err = profiles.UndoMerge(db, a, uuid.MustParse(d.ID))
	if !errors.Is(err, profiles.ErrUnsafeUndo) {
		t.Fatalf("expected refusal after a moved link changed, got %v", err)
	}

	// 3. survivor merged into a third record afterwards
	s, m = newPair("three")
	third := mkPerson(t, db, a, "Third", "Person", "third@example.com", "", nil)
	d, err = profiles.MergePeople(db, a, s, m)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := profiles.MergePeople(db, a, third, s); err != nil {
		t.Fatal(err)
	}
	_, err = profiles.UndoMerge(db, a, uuid.MustParse(d.ID))
	if !errors.Is(err, profiles.ErrUnsafeUndo) || !strings.Contains(profiles.UserMessage(err), "merged into another record") {
		t.Fatalf("expected refusal, got %v", err)
	}

	// 4. a new timeline note on the survivor does not block undo, and stays
	s, m = newPair("four")
	d, err = profiles.MergePeople(db, a, s, m)
	if err != nil {
		t.Fatal(err)
	}
	note, err := profiles.AddInteraction(db, a, profiles.InteractionInput{ContactID: &s, Kind: "NOTE", Summary: "added after merge"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := profiles.UndoMerge(db, a, uuid.MustParse(d.ID)); err != nil {
		t.Fatalf("undo should still be safe: %v", err)
	}
	if n := count(t, db, &models.ProfileInteraction{}, "id = ?", note.ID); n != 1 {
		t.Fatal("later timeline entry must be kept")
	}
}

func TestMergeCompaniesAndUndo(t *testing.T) {
	db := setup(t)
	a := actorFor(t, db, tenantA, true)
	s := mkCompany(t, db, a, "Mukuba Copper Ltd", "mukuba.example.com")
	m := mkCompany(t, db, a, "Mukuba Cu Holdings", "")
	child := mkCompany(t, db, a, "Child Ltd", "")
	if _, err := profiles.UpdateCompany(db, a, child, profiles.UpdateCompanyInput{ParentID: strPtr(m.String())}); err != nil {
		t.Fatal(err)
	}
	if _, err := profiles.UpdateCompany(db, a, m, profiles.UpdateCompanyInput{Fields: map[string]string{"industry": "Mining", "notes": "from M"}}); err != nil {
		t.Fatal(err)
	}
	p1 := mkPerson(t, db, a, "Only", "AtM", "p1@example.com", "", &m)
	p2 := mkPerson(t, db, a, "Both", "Places", "p2@example.com", "", &s)
	if _, err := profiles.AddLink(db, a, profiles.LinkInput{ContactID: p2, AccountID: m}); err != nil {
		t.Fatal(err)
	}
	owner := testdb.User(t, db, tenantA, "super_admin")
	mkDoc := func(title string) models.Document {
		d := models.Document{TenantBaseModel: models.TenantBaseModel{TenantID: tenantA}, OwnerID: owner.ID, CreatedByID: owner.ID, Title: title, DocumentType: "report", FilePath: "x", FileName: "x.pdf", VisibilityLevel: "public"}
		if err := db.Create(&d).Error; err != nil {
			t.Fatal(err)
		}
		return d
	}
	shared, onlyM := mkDoc("shared"), mkDoc("only m")
	for _, l := range []models.CompanyDocument{
		{TenantBaseModel: models.TenantBaseModel{TenantID: tenantA}, AccountID: s, DocumentID: shared.ID},
		{TenantBaseModel: models.TenantBaseModel{TenantID: tenantA}, AccountID: m, DocumentID: shared.ID},
		{TenantBaseModel: models.TenantBaseModel{TenantID: tenantA}, AccountID: m, DocumentID: onlyM.ID},
	} {
		if err := db.Create(&l).Error; err != nil {
			t.Fatal(err)
		}
	}
	bu := models.BusinessUnit{TenantID: tenantA, AccountID: m, Name: "Smelter"}
	db.Create(&bu)
	if _, err := profiles.AddInteraction(db, a, profiles.InteractionInput{AccountID: &m, Kind: "MEETING", Summary: "Site visit"}); err != nil {
		t.Fatal(err)
	}
	before := dump(t, db, tenantA)

	dto, err := profiles.MergeCompanies(db, a, s, m)
	if err != nil {
		t.Fatal(err)
	}
	var surv models.Account
	db.First(&surv, "id = ?", s)
	if surv.Industry != "Mining" || surv.Notes != "from M" {
		t.Fatalf("blanks filled from the merged company: %+v", surv)
	}
	if !strings.Contains(surv.Aliases, "Mukuba Cu Holdings") {
		t.Fatalf("merged name kept as alias: %s", surv.Aliases)
	}
	if n := count(t, db, &models.PersonCompanyLink{}, "account_id = ? AND end_date IS NULL", s); n != 2 {
		t.Fatalf("both people linked to the survivor once, got %d", n)
	}
	var c1 models.Contact
	db.First(&c1, "id = ?", p1)
	if c1.AccountID == nil || *c1.AccountID != s {
		t.Fatalf("legacy pointer follows the merge: %+v", c1.AccountID)
	}
	if n := count(t, db, &models.CompanyDocument{}, "account_id = ?", s); n != 2 {
		t.Fatalf("shared document appears once, got %d", n)
	}
	var ch models.Account
	db.First(&ch, "id = ?", child)
	if ch.ParentAccountID == nil || *ch.ParentAccountID != s {
		t.Fatal("child company re-parented")
	}
	if n := count(t, db, &models.BusinessUnit{}, "account_id = ?", s); n != 1 {
		t.Fatal("business unit moves")
	}
	if n := count(t, db, &models.ProfileInteraction{}, "account_id = ? AND kind = 'MEETING'", s); n != 1 {
		t.Fatal("timeline moves")
	}
	if cos, err := profiles.ListCompanies(db, a, profiles.CompanyFilter{Search: "Holdings"}); err != nil || cos.Total != 1 {
		t.Fatalf("merged name is findable through the survivor's alias: %v %+v", err, cos)
	}

	if _, err := profiles.UndoMerge(db, a, uuid.MustParse(dto.ID)); err != nil {
		t.Fatal(err)
	}
	if after := dump(t, db, tenantA); after != before {
		t.Fatalf("undo must restore exactly\nbefore: %s\nafter:  %s", before, after)
	}
}

func strPtr(s string) *string { return &s }

// ---------------------------------------------------------------- tenant isolation

func TestTenantIsolation(t *testing.T) {
	db := setup(t)
	a := actorFor(t, db, tenantA, true)
	b := actorFor(t, db, tenantB, true)
	coA := mkCompany(t, db, a, "Alpha Ltd", "alpha.example.com")
	pA := mkPerson(t, db, a, "Alice", "Alpha", "alice@alpha.example.com", "0977111111", &coA)
	coB := mkCompany(t, db, b, "Beta Ltd", "beta.example.com")
	pB := mkPerson(t, db, b, "Bob", "Beta", "bob@beta.example.com", "", &coB)

	notFound := func(name string, err error) {
		t.Helper()
		if !errors.Is(err, profiles.ErrNotFound) {
			t.Errorf("%s: expected not found, got %v", name, err)
		}
	}
	_, err := profiles.GetPerson(db, b, pA)
	notFound("GetPerson", err)
	_, err = profiles.GetCompany(db, b, coA)
	notFound("GetCompany", err)
	_, err = profiles.UpdatePerson(db, b, pA, profiles.UpdatePersonInput{Fields: map[string]string{"title": "x"}})
	notFound("UpdatePerson", err)
	_, err = profiles.UpdateCompany(db, b, coA, profiles.UpdateCompanyInput{Fields: map[string]string{"industry": "x"}})
	notFound("UpdateCompany", err)
	_, err = profiles.Timeline(db, b, profiles.EntityPerson, pA, 1, 10)
	notFound("Timeline", err)
	_, err = profiles.AddInteraction(db, b, profiles.InteractionInput{ContactID: &pA, Kind: "NOTE", Summary: "x"})
	notFound("AddInteraction", err)
	_, err = profiles.AddLink(db, b, profiles.LinkInput{ContactID: pB, AccountID: coA})
	notFound("AddLink to other tenant's company", err)
	_, err = profiles.AddLink(db, b, profiles.LinkInput{ContactID: pA, AccountID: coB})
	notFound("AddLink of other tenant's person", err)
	_, err = profiles.ChangeJob(db, b, profiles.ChangeJobInput{ContactID: pB, NewCompanyID: coA})
	notFound("ChangeJob to other tenant's company", err)
	_, err = profiles.CreatePerson(db, b, profiles.PersonInput{FirstName: "X", LastName: "Y", CompanyID: &coA}, profiles.CreateOptions{})
	notFound("CreatePerson with other tenant's company", err)
	_, err = profiles.MergePeople(db, b, pB, pA)
	notFound("MergePeople across tenants", err)
	_, err = profiles.MergeCompanies(db, b, coB, coA)
	notFound("MergeCompanies across tenants", err)
	_, err = profiles.SaveFieldValue(db, b, profiles.EntityPerson, pA, "title", "x", profiles.SourceInput{})
	notFound("SaveFieldValue", err)
	_, err = profiles.UpdateCompany(db, b, coB, profiles.UpdateCompanyInput{ParentID: strPtr(coA.String())})
	if !errors.Is(err, profiles.ErrInvalid) {
		t.Errorf("parent from another tenant must be refused, got %v", err)
	}

	// lists and duplicate checks only see the caller's tenant
	pl, perr := profiles.ListPeople(db, b, profiles.PersonFilter{})
	people := mustPage(t, pl, perr)
	if len(people) != 1 || people[0]["id"] != pB.String() {
		t.Errorf("tenant B must only see its own people: %v", people)
	}
	m, err := profiles.MatchPerson(db, tenantB, profiles.PersonMatchInput{FirstName: "Alice", LastName: "Alpha", Email: "alice@alpha.example.com", Phone: "0977111111"})
	if err != nil || len(m.Candidates) != 0 {
		t.Errorf("duplicate matching must not see other tenants: %v %+v", err, m)
	}
	mc, err := profiles.MatchCompany(db, tenantB, profiles.CompanyMatchInput{Name: "Alpha Ltd", Domain: "alpha.example.com"})
	if err != nil || len(mc.Candidates) != 0 {
		t.Errorf("company matching must not see other tenants: %v %+v", err, mc)
	}
	// the same email in two tenants is two different people
	res, err := profiles.CreatePerson(db, b, profiles.PersonInput{FirstName: "Alice", LastName: "Alpha", Email: "alice@alpha.example.com"}, profiles.CreateOptions{})
	if err != nil || res.Outcome != profiles.OutcomeCreated {
		t.Errorf("same email in another tenant is not a duplicate: %v %+v", err, res)
	}
	// merges and field sources are tenant scoped too
	d, err := profiles.MergePeople(db, a, pA, mkPerson(t, db, a, "Dup", "Alice", "dup@x.example.com", "", nil))
	if err != nil {
		t.Fatal(err)
	}
	_, err = profiles.UndoMerge(db, b, uuid.MustParse(d.ID))
	notFound("UndoMerge", err)
	_, err = profiles.GetMerge(db, b, uuid.MustParse(d.ID))
	notFound("GetMerge", err)
	var fv models.ProfileFieldValue
	db.First(&fv, "tenant_id = ?", tenantA)
	notFound("ConfirmFieldValue", profiles.ConfirmFieldValue(db, b, fv.ID))
}

// ---------------------------------------------------------------- privacy

func TestMaskingEverywhereAndSearchCannotProbe(t *testing.T) {
	db := setup(t)
	admin := actorFor(t, db, tenantA, true)
	masked := actorFor(t, db, tenantA, false)
	co := mkCompany(t, db, admin, "Mukuba Copper Ltd", "mukuba.example.com")
	if _, err := profiles.UpdateCompany(db, admin, co, profiles.UpdateCompanyInput{Fields: map[string]string{
		"phone": "0977999888", "email": "ops@mukuba.example.com", "background_notes": "SECRETBG", "reputation_notes": "SECRETREP", "notes": "SECRETNOTE"}}); err != nil {
		t.Fatal(err)
	}
	res, err := profiles.CreatePerson(db, admin, profiles.PersonInput{
		FirstName: "Bwalya", LastName: "Mwansa", Email: "bwalya.private@mukuba.example.com", Phone: "0977123456", Title: "Head of Procurement",
		Notes: "SECRETPERSONNOTE", StatedNeeds: "SECRETNEED", Commitments: "SECRETCOMMIT", Interests: []string{"SECRETINTEREST"}, LinkedInURL: "https://linkedin.example.com/in/secret", CompanyID: &co,
	}, profiles.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	p := res.ID
	if _, err := profiles.AddInteraction(db, admin, profiles.InteractionInput{ContactID: &p, Kind: "NOTE", Summary: "SECRETTIMELINE"}); err != nil {
		t.Fatal(err)
	}
	secrets := []string{"bwalya.private", "123456", "SECRET", "linkedin.example.com", "999888", "ops@mukuba"}
	assertNoLeak := func(name string, v interface{}) {
		t.Helper()
		b, _ := json.Marshal(v)
		for _, s := range secrets {
			if strings.Contains(string(b), s) {
				t.Errorf("%s leaks %q: %s", name, s, b)
			}
		}
	}
	assertLeaks := func(name string, v interface{}) {
		t.Helper()
		b, _ := json.Marshal(v)
		if !strings.Contains(string(b), "bwalya.private") && !strings.Contains(string(b), "ops@mukuba") {
			t.Errorf("%s should show real values to privileged users: %s", name, b)
		}
	}

	pm, err := profiles.GetPerson(db, masked, p)
	if err != nil {
		t.Fatal(err)
	}
	assertNoLeak("GetPerson", pm)
	if pm.FullName != "Bwalya Mwansa" || pm.Title != "Head of Procurement" || !pm.Masked {
		t.Errorf("names and titles stay visible: %+v", pm)
	}
	pa, _ := profiles.GetPerson(db, admin, p)
	assertLeaks("GetPerson(admin)", pa)

	list, err := profiles.ListPeople(db, masked, profiles.PersonFilter{})
	assertNoLeak("ListPeople", mustPage(t, list, err))
	cm, err := profiles.GetCompany(db, masked, co)
	assertNoLeak("GetCompany", cm)
	if err != nil {
		t.Fatal(err)
	}
	cl, err := profiles.ListCompanies(db, masked, profiles.CompanyFilter{})
	assertNoLeak("ListCompanies", mustPage(t, cl, err))
	ca, _ := profiles.GetCompany(db, admin, co)
	assertLeaks("GetCompany(admin)", ca)

	tl, err := profiles.Timeline(db, masked, profiles.EntityPerson, p, 1, 50)
	items := mustPage(t, tl, err)
	assertNoLeak("Timeline", items)
	if len(items) < 2 {
		t.Errorf("masked users still see that interactions happened: %v", items)
	}
	links, _ := profiles.CompanyLinks(db, masked, co, true)
	assertNoLeak("CompanyLinks", links)

	// duplicate candidates do not say which detail matched
	m, _ := profiles.MatchPerson(db, tenantA, profiles.PersonMatchInput{FirstName: "Bwalya", LastName: "Mwansa", Email: "bwalya.private@mukuba.example.com"})
	if m.Level != profiles.MatchStrong {
		t.Fatalf("setup: expected strong match, got %s", m.Level)
	}
	assertNoLeak("duplicate candidates", m.MaskedForViewer(masked))
	for _, c := range m.MaskedForViewer(masked).Candidates {
		for _, r := range c.Reasons {
			if r == profiles.ReasonEmail || r == profiles.ReasonPhone {
				t.Errorf("reason %s must be hidden from masked viewers", r)
			}
		}
	}

	// merge snapshots
	other := mkPerson(t, db, admin, "Bwalya", "Mwansa", "another@example.com", "", nil)
	md, err := profiles.MergePeople(db, admin, p, other)
	if err != nil {
		t.Fatal(err)
	}
	gm, err := profiles.GetMerge(db, masked, uuid.MustParse(md.ID))
	if err != nil {
		t.Fatal(err)
	}
	assertNoLeak("GetMerge", gm)
	if b, _ := json.Marshal(gm); !strings.Contains(string(b), "another@example") && strings.Contains(string(b), "another@") {
		t.Errorf("snapshot leaks: %s", b)
	}
	ga, _ := profiles.GetMerge(db, admin, uuid.MustParse(md.ID))
	if b, _ := json.Marshal(ga); !strings.Contains(string(b), "another@example.com") {
		t.Errorf("privileged snapshot should include the data: %s", b)
	}

	// provenance values
	src, err := profiles.FieldSources(db, masked, profiles.EntityPerson, p)
	if err != nil {
		t.Fatal(err)
	}
	assertNoLeak("FieldSources", src)

	// search must not probe masked values
	for _, term := range []string{"bwalya.private", "0977123456", "123456", "SECRETPERSONNOTE", "secretperson"} {
		pl, err := profiles.ListPeople(db, masked, profiles.PersonFilter{Search: term})
		if err != nil || pl.Total != 0 {
			t.Errorf("masked viewer must not find people by hidden value %q: %v %+v", term, err, pl)
		}
		pl, err = profiles.ListPeople(db, admin, profiles.PersonFilter{Search: term})
		if err != nil || pl.Total != 1 {
			t.Errorf("privileged viewer can search %q: %v %+v", term, err, pl)
		}
	}
	for _, term := range []string{"ops@mukuba", "999888"} {
		cl, err := profiles.ListCompanies(db, masked, profiles.CompanyFilter{Search: term})
		if err != nil || cl.Total != 0 {
			t.Errorf("masked viewer must not find companies by hidden value %q: %v %+v", term, err, cl)
		}
		cl, err = profiles.ListCompanies(db, admin, profiles.CompanyFilter{Search: term})
		if err != nil || cl.Total != 1 {
			t.Errorf("privileged viewer can search companies %q: %v %+v", term, err, cl)
		}
	}
	if pl, _ := profiles.ListPeople(db, masked, profiles.PersonFilter{Search: "Mwansa"}); pl.Total != 1 {
		t.Error("names stay searchable")
	}
}

func TestMaskedValuesAreNeverSavedBack(t *testing.T) {
	db := setup(t)
	admin := actorFor(t, db, tenantA, true)
	masked := actorFor(t, db, tenantA, false)
	p := mkPerson(t, db, admin, "Bwalya", "Mwansa", "real@example.com", "0977123456", nil)
	if _, err := profiles.UpdatePerson(db, admin, p, profiles.UpdatePersonInput{Fields: map[string]string{"notes": "real note"}}); err != nil {
		t.Fatal(err)
	}
	view, _ := profiles.GetPerson(db, masked, p)
	// the form echoes everything it was shown, plus a real edit
	_, err := profiles.UpdatePerson(db, masked, p, profiles.UpdatePersonInput{
		Fields:    map[string]string{"email": view.Email, "phone": view.Phone, "notes": view.Notes, "title": "New title"},
		Interests: &view.Interests,
	})
	if err != nil {
		t.Fatal(err)
	}
	var c models.Contact
	db.First(&c, "id = ?", p)
	if c.Email != "real@example.com" || c.Phone != "0977123456" || c.Notes != "real note" || c.JobTitle != "New title" {
		t.Fatalf("masked placeholders must be ignored and real edits kept: %+v", c)
	}
	if n := count(t, db, &models.ProfileFieldValue{}, "entity_id = ? AND value LIKE ?", p, "%"+profiles.MaskChar+"%"); n != 0 {
		t.Fatalf("no masked value may reach provenance, got %d rows", n)
	}
	// direct writes of a masked value are rejected
	if _, err := profiles.SaveFieldValue(db, masked, profiles.EntityPerson, p, "email", view.Email, profiles.SourceInput{}); !errors.Is(err, profiles.ErrInvalid) {
		t.Fatalf("expected invalid, got %v", err)
	}
	if _, err := profiles.CreatePerson(db, masked, profiles.PersonInput{FirstName: "A", LastName: "B", Email: "a@b.co", Notes: view.Notes}, profiles.CreateOptions{}); !errors.Is(err, profiles.ErrInvalid) {
		t.Fatalf("create with a masked value must be refused, got %v", err)
	}
	if _, err := profiles.AddInteraction(db, masked, profiles.InteractionInput{ContactID: &p, Kind: "NOTE", Summary: profiles.MaskText("x")}); !errors.Is(err, profiles.ErrInvalid) {
		t.Fatalf("a masked summary must be refused, got %v", err)
	}
	co := mkCompany(t, db, admin, "Alpha Ltd", "")
	if _, err := profiles.UpdateCompany(db, admin, co, profiles.UpdateCompanyInput{Fields: map[string]string{"notes": "keep me"}}); err != nil {
		t.Fatal(err)
	}
	cv, _ := profiles.GetCompany(db, masked, co)
	if _, err := profiles.UpdateCompany(db, masked, co, profiles.UpdateCompanyInput{Fields: map[string]string{"notes": cv.Notes, "industry": "Retail"}}); err != nil {
		t.Fatal(err)
	}
	var a models.Account
	db.First(&a, "id = ?", co)
	if a.Notes != "keep me" || a.Industry != "Retail" {
		t.Fatalf("company: %+v", a)
	}
}

func TestAuditEntriesNeverContainRawValues(t *testing.T) {
	db := setup(t)
	a := actorFor(t, db, tenantA, true)
	res, err := profiles.CreatePerson(db, a, profiles.PersonInput{FirstName: "Bwalya", LastName: "Mwansa", Email: "audit.secret@example.com", Phone: "0977000111", Notes: "audit secret note"}, profiles.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := profiles.UpdatePerson(db, a, res.ID, profiles.UpdatePersonInput{Fields: map[string]string{"email": "audit.secret2@example.com", "notes": "audit secret note 2"}}); err != nil {
		t.Fatal(err)
	}
	other := mkPerson(t, db, a, "Bwalya", "Mwansa", "audit.other@example.com", "", nil)
	md, err := profiles.MergePeople(db, a, res.ID, other)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := profiles.UndoMerge(db, a, uuid.MustParse(md.ID)); err != nil {
		t.Fatal(err)
	}
	co := mkCompany(t, db, a, "Audit Co", "audit.example.com")
	if _, err := profiles.UpdateCompany(db, a, co, profiles.UpdateCompanyInput{Fields: map[string]string{"notes": "audit secret company note"}}); err != nil {
		t.Fatal(err)
	}

	var logs []models.AuditLog
	db.Where("tenant_id = ?", tenantA).Find(&logs)
	seen := map[string]bool{}
	for _, l := range logs {
		seen[l.Action] = true
		for _, bad := range []string{"audit.secret", "0977000111", "audit secret", "audit.other"} {
			if strings.Contains(l.Details, bad) {
				t.Errorf("audit %s leaks %q: %s", l.Action, bad, l.Details)
			}
		}
		if l.UserID != a.UserID || l.TenantID != tenantA {
			t.Errorf("audit row must name the actor and tenant: %+v", l)
		}
	}
	for _, want := range []string{"PROFILE_PERSON_CREATE", "PROFILE_PERSON_UPDATE", "PROFILE_MERGE", "PROFILE_MERGE_UNDO", "PROFILE_COMPANY_CREATE", "PROFILE_COMPANY_UPDATE"} {
		if !seen[want] {
			t.Errorf("missing audit entry %s (have %v)", want, seen)
		}
	}
}

// ---------------------------------------------------------------- documents

func TestCompanyDocumentsRespectDocumentAccessRules(t *testing.T) {
	db := setup(t)
	admin := actorFor(t, db, tenantA, true)
	user := actorFor(t, db, tenantA, false)
	other := testdb.User(t, db, tenantA, "user")
	co := mkCompany(t, db, admin, "Alpha Ltd", "")
	mk := func(title, vis string, owner uuid.UUID) models.Document {
		d := models.Document{TenantBaseModel: models.TenantBaseModel{TenantID: tenantA}, OwnerID: owner, CreatedByID: owner, Title: title, DocumentType: "report", FilePath: "x", FileName: title + ".pdf", VisibilityLevel: vis}
		if err := db.Create(&d).Error; err != nil {
			t.Fatal(err)
		}
		return d
	}
	public := mk("public", "public", other.ID)
	mine := mk("mine", "restricted", user.UserID)
	hidden := mk("hidden", "restricted", other.ID)
	dept := mk("dept", "department", other.ID)

	for _, d := range []models.Document{public, hidden} {
		if err := profiles.LinkDocument(db, admin, co, d.ID); err != nil {
			t.Fatal(err)
		}
	}
	if err := profiles.LinkDocument(db, admin, co, public.ID); err != nil {
		t.Fatalf("linking twice is harmless: %v", err)
	}
	if n := count(t, db, &models.CompanyDocument{}, "account_id = ?", co); n != 2 {
		t.Fatalf("expected 2 links, got %d", n)
	}
	// the user can link what they can open, and not what they cannot (reported as not found)
	if err := profiles.LinkDocument(db, user, co, mine.ID); err != nil {
		t.Fatal(err)
	}
	for _, d := range []models.Document{hidden, dept} {
		if err := profiles.LinkDocument(db, user, co, d.ID); !errors.Is(err, profiles.ErrNotFound) {
			t.Fatalf("user must not link a document they cannot open: %v", err)
		}
	}
	docs, err := profiles.ListCompanyDocuments(db, user, co)
	if err != nil {
		t.Fatal(err)
	}
	titles := map[string]bool{}
	for _, d := range docs {
		titles[d.Title] = true
	}
	if !titles["public"] || !titles["mine"] || titles["hidden"] || len(docs) != 2 {
		t.Fatalf("the user may only see documents they can open: %v", titles)
	}
	all, _ := profiles.ListCompanyDocuments(db, admin, co)
	if len(all) != 3 {
		t.Fatalf("admin sees all linked documents, got %d", len(all))
	}
	if err := profiles.UnlinkDocument(db, admin, co, hidden.ID); err != nil {
		t.Fatal(err)
	}
	if n := count(t, db, &models.CompanyDocument{}, "account_id = ?", co); n != 2 {
		t.Fatalf("expected 2 links after unlinking, got %d", n)
	}
	if err := profiles.UnlinkDocument(db, admin, co, hidden.ID); !errors.Is(err, profiles.ErrNotFound) {
		t.Fatalf("expected not found, got %v", err)
	}
}

// ---------------------------------------------------------------- lists

func TestListFiltersAndPagination(t *testing.T) {
	db := setup(t)
	a := actorFor(t, db, tenantA, true)
	co := mkCompany(t, db, a, "Alpha Ltd", "")
	for i := 0; i < 25; i++ {
		id := mkPerson(t, db, a, fmt.Sprintf("Person%02d", i), "Test", fmt.Sprintf("p%02d@example.com", i), "", &co)
		if i%5 == 0 {
			if _, err := profiles.UpdatePerson(db, a, id, profiles.UpdatePersonInput{Fields: map[string]string{"buying_role": "DECISION_MAKER"}}); err != nil {
				t.Fatal(err)
			}
		}
	}
	p1, err := profiles.ListPeople(db, a, profiles.PersonFilter{Page: 1, PageSize: 10})
	if err != nil || p1.Total != 25 || len(mustPage(t, p1, nil)) != 10 {
		t.Fatalf("page 1: %v %+v", err, p1)
	}
	p3, _ := profiles.ListPeople(db, a, profiles.PersonFilter{Page: 3, PageSize: 10})
	if len(mustPage(t, p3, nil)) != 5 {
		t.Fatalf("page 3 should hold the remaining 5")
	}
	dm, _ := profiles.ListPeople(db, a, profiles.PersonFilter{BuyingRole: "DECISION_MAKER"})
	if dm.Total != 5 {
		t.Fatalf("buying role filter: %d", dm.Total)
	}
	byCo, _ := profiles.ListPeople(db, a, profiles.PersonFilter{CompanyID: co.String(), Search: "person07"})
	if byCo.Total != 1 {
		t.Fatalf("company filter + search: %d", byCo.Total)
	}
	if _, err := profiles.ListPeople(db, a, profiles.PersonFilter{CompanyID: "nope"}); !errors.Is(err, profiles.ErrInvalid) {
		t.Fatalf("bad id: %v", err)
	}
	// LIKE wildcards in search are literal
	if r, _ := profiles.ListPeople(db, a, profiles.PersonFilter{Search: "%"}); r.Total != 0 {
		t.Fatalf("percent sign must not match everything, got %d", r.Total)
	}
	cs, _ := profiles.ListCompanies(db, a, profiles.CompanyFilter{Search: "alpha"})
	items := mustPage(t, cs, nil)
	if cs.Total != 1 || items[0]["people_count"].(float64) != 25 {
		t.Fatalf("company list with people count: %+v", items)
	}
}

// ---------------------------------------------------------------- seed

func TestSeedDemoIsIdempotentAndFictional(t *testing.T) {
	db := setup(t)
	for i := 0; i < 2; i++ {
		if err := profiles.SeedDemo(db, tenantA, nil); err != nil {
			t.Fatal(err)
		}
	}
	if n := count(t, db, &models.Account{}, "tenant_id = ?", tenantA); n != 8 {
		t.Fatalf("expected 8 demo companies, got %d", n)
	}
	if n := count(t, db, &models.Contact{}, "tenant_id = ?", tenantA); n != 10 {
		t.Fatalf("expected 10 demo people, got %d", n)
	}
	if n := count(t, db, &models.Account{}, "name = 'Mukuba Copper Ltd'"); n != 1 {
		t.Fatal("Mukuba Copper missing")
	}
	if n := count(t, db, &models.Contact{}, "first_name = 'Bwalya' AND last_name = 'Mwansa'"); n != 1 {
		t.Fatal("Bwalya Mwansa missing")
	}
	if n := count(t, db, &models.Account{}, "domain NOT LIKE '%.example.com'"); n != 0 {
		t.Fatal("all demo domains must be example.com")
	}
	if n := count(t, db, &models.Contact{}, "email NOT LIKE '%.example.com'"); n != 0 {
		t.Fatal("all demo emails must be example.com")
	}
	if n := count(t, db, &models.PersonCompanyLink{}, "end_date IS NOT NULL"); n != 1 {
		t.Fatalf("one demo person has a past employer, got %d ended links", n)
	}
	if n := count(t, db, &models.ProfileFieldValue{}, "status = 'AI_SUGGESTED' AND NOT is_current"); n != 1 {
		t.Fatalf("one AI suggestion is kept beside a confirmed value, got %d", n)
	}
	if n := count(t, db, &models.Account{}, "tenant_id = ?", tenantB); n != 0 {
		t.Fatal("seed only touches the tenant it was given")
	}
}
