package profiles_test

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"backend/models"
	"backend/modules/profiles"

	"github.com/google/uuid"
)

// H2c: column defaults (STAFF/USER/UNKNOWN) are not confirmed data.
func TestColumnDefaultsDoNotBlockConfirmedOrAIValues(t *testing.T) {
	db := setup(t)
	a := actorFor(t, db, tenantA, true)
	p := mkPerson(t, db, a, "Def", "Ault", "", "", nil)
	r, err := profiles.SaveFieldValue(db, a, profiles.EntityPerson, p, "seniority", "DIRECTOR", profiles.SourceInput{Type: profiles.SourceCard, Status: profiles.StatusAISuggested, Confidence: 0.6})
	if err != nil || !r.Applied {
		t.Fatalf("an AI value must fill a column default: %+v %v", r, err)
	}
}

// H2a: a confirmed (form) value replaces an AI value even in fill-only mode.
func TestConfirmedBeatsAIEvenFillOnly(t *testing.T) {
	db := setup(t)
	a := actorFor(t, db, tenantA, true)
	p := mkPerson(t, db, a, "Fill", "Only", "", "", nil)
	if _, err := profiles.SaveFieldValue(db, a, profiles.EntityPerson, p, "title", "AI Title", profiles.SourceInput{Type: profiles.SourceCard, Status: profiles.StatusAISuggested, Confidence: 0.9}); err != nil {
		t.Fatal(err)
	}
	r, err := profiles.SaveFieldValue(db, a, profiles.EntityPerson, p, "title", "Real Title", profiles.SourceInput{Type: profiles.SourceForm, FillOnly: true})
	if err != nil || !r.Applied {
		t.Fatalf("confirmed must beat AI: %+v %v", r, err)
	}
	// but fill-only still never replaces a confirmed value
	r, _ = profiles.SaveFieldValue(db, a, profiles.EntityPerson, p, "title", "Other", profiles.SourceInput{Type: profiles.SourceForm, FillOnly: true})
	if r.Applied {
		t.Error("fill-only replaced a confirmed value")
	}
}

// H2d: an AI value cannot refill a field the user cleared.
func TestAIDoesNotRefillClearedField(t *testing.T) {
	db := setup(t)
	a := actorFor(t, db, tenantA, true)
	p := mkPerson(t, db, a, "Clear", "Me", "", "", nil)
	profiles.SaveFieldValue(db, a, profiles.EntityPerson, p, "title", "Manager", profiles.SourceInput{Type: profiles.SourceManual})
	if _, err := profiles.UpdatePerson(db, a, p, profiles.UpdatePersonInput{Fields: map[string]string{"title": ""}}); err != nil {
		t.Fatal(err)
	}
	r, _ := profiles.SaveFieldValue(db, a, profiles.EntityPerson, p, "title", "AI Guess", profiles.SourceInput{Type: profiles.SourceCard, Status: profiles.StatusAISuggested, Confidence: 0.9})
	if r.Applied {
		t.Fatal("AI refilled a cleared field")
	}
}

// M8: an invalid unreviewed AI value is skipped, not fatal.
func TestInvalidAIValueIsSkipped(t *testing.T) {
	db := setup(t)
	a := actorFor(t, db, tenantA, true)
	co := mkCompany(t, db, a, "Mail Co", "")
	r, err := profiles.SaveFieldValue(db, a, profiles.EntityCompany, co, "email", "not-an-email", profiles.SourceInput{Type: profiles.SourceCard, Status: profiles.StatusAISuggested, Confidence: 0.4})
	if err != nil || !r.Skipped {
		t.Fatalf("want skipped, got %+v %v", r, err)
	}
}

// H5: masked viewers cannot probe an email or phone through matching or create.
func TestMaskedMatchingIgnoresContactDetails(t *testing.T) {
	db := setup(t)
	admin := actorFor(t, db, tenantA, true)
	masked := actorFor(t, db, tenantA, false)
	mkPerson(t, db, admin, "Secret", "Person", "secret@x.example", "0977000111", nil)
	for _, in := range []profiles.PersonMatchInput{
		{FirstName: "Guess", LastName: "Who", Email: "secret@x.example", Masked: true},
		{FirstName: "Guess", LastName: "Who", Phone: "0977000111", Masked: true},
	} {
		m, _ := profiles.MatchPerson(db, tenantA, in)
		if m.Level != profiles.MatchNone {
			t.Errorf("a guessed detail produced a match: %+v", m)
		}
	}
	res, err := profiles.CreatePerson(db, masked, profiles.PersonInput{FirstName: "Guess", LastName: "Who", Phone: "0977000111"}, profiles.CreateOptions{})
	if err != nil || res.Outcome != profiles.OutcomeCreated {
		t.Fatalf("a guessed phone must not reveal a match: %+v %v", res, err)
	}
	// a name match gives the same answer with or without the detail
	m, _ := profiles.MatchPerson(db, tenantA, profiles.PersonMatchInput{FirstName: "Secret", LastName: "Person", Phone: "0977000111", Masked: true})
	m2, _ := profiles.MatchPerson(db, tenantA, profiles.PersonMatchInput{FirstName: "Secret", LastName: "Person", Phone: "0977999999", Masked: true})
	if m.Level != m2.Level || len(m.Candidates) != len(m2.Candidates) || m.Level != profiles.MatchPossible {
		t.Errorf("answers differ with the detail: %v vs %v", m.Level, m2.Level)
	}
	if v := m.MaskedForViewer(masked); v.Candidates[0].Score != 0 || v.Candidates[0].Level != profiles.MatchPossible {
		t.Errorf("score and level must be unified: %+v", v.Candidates[0])
	}
}

// H6: an exact email is found even when hundreds of fuzzy name hits exist.
func TestExactMatchNotLostBehindLimit(t *testing.T) {
	db := setup(t)
	a := actorFor(t, db, tenantA, true)
	target := mkPerson(t, db, a, "Target", "Banda", "target@exact.example", "", nil)
	rows := make([]models.Contact, 0, 260)
	for i := 0; i < 260; i++ {
		c := models.Contact{TenantID: tenantA, FirstName: "Banda", LastName: fmt.Sprintf("Person%d", i), Status: "ACTIVE"}
		c.ID = uuid.New()
		profiles.RecomputeContact(&c)
		c.UpdatedAt = c.CreatedAt
		rows = append(rows, c)
	}
	if err := db.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	m, _ := profiles.MatchPerson(db, tenantA, profiles.PersonMatchInput{FirstName: "Banda", Email: "target@exact.example"})
	if m.Level != profiles.MatchStrong || m.Best().ID != target {
		t.Fatalf("exact email lost: %+v", m.Best())
	}
}

// M7: role mailboxes and clearly different names are only possible matches; explicit create is honoured.
func TestRoleMailboxAndConflictingNamesArePossible(t *testing.T) {
	db := setup(t)
	a := actorFor(t, db, tenantA, true)
	mkPerson(t, db, a, "John", "Banda", "john@x.example", "0977123123", nil)
	mkPerson(t, db, a, "Mary", "Zulu", "info@y.example", "", nil)
	if m, _ := profiles.MatchPerson(db, tenantA, profiles.PersonMatchInput{FirstName: "Joan", LastName: "Banda", Email: "john@x.example"}); m.Level != profiles.MatchPossible {
		t.Errorf("same email, Joan vs John: %s", m.Level)
	}
	if m, _ := profiles.MatchPerson(db, tenantA, profiles.PersonMatchInput{FirstName: "Joan", LastName: "Banda", Phone: "0977123123"}); m.Level != profiles.MatchPossible {
		t.Errorf("same phone, Joan vs John: %s", m.Level)
	}
	if m, _ := profiles.MatchPerson(db, tenantA, profiles.PersonMatchInput{FirstName: "Mary", LastName: "Zulu", Email: "info@y.example"}); m.Level != profiles.MatchPossible {
		t.Errorf("role mailbox: %s", m.Level)
	}
	if m, _ := profiles.MatchPerson(db, tenantA, profiles.PersonMatchInput{FirstName: "J.", LastName: "Banda", Email: "john@x.example"}); m.Level != profiles.MatchStrong {
		t.Errorf("initial vs name is still strong: %s", m.Level)
	}
	res, err := profiles.CreatePerson(db, a, profiles.PersonInput{FirstName: "John", LastName: "Banda", Email: "john@x.example"}, profiles.CreateOptions{ConfirmCreate: true})
	if err != nil || res.Outcome != profiles.OutcomeCreated {
		t.Errorf("explicit create ignored on a strong match: %+v %v", res, err)
	}
}

// L1/L2: mobile numbers match and "+260 (0)..." normalises.
func TestMobileMatchAndTrunkZero(t *testing.T) {
	if got := profiles.NormalizePhone("+260 (0)211 123 456"); got != "+260211123456" {
		t.Errorf("trunk zero: %s", got)
	}
	db := setup(t)
	a := actorFor(t, db, tenantA, true)
	p := mkPerson(t, db, a, "Mob", "Ile", "", "", nil)
	if err := db.Model(&models.Contact{}).Where("id = ?", p).Update("mobile", "0966555444").Error; err != nil {
		t.Fatal(err)
	}
	var c models.Contact
	db.First(&c, "id = ?", p)
	profiles.RecomputeContact(&c)
	db.Model(&c).UpdateColumn("normalized_mobile", c.NormalizedMobile)
	m, _ := profiles.MatchPerson(db, tenantA, profiles.PersonMatchInput{FirstName: "Mob", LastName: "Ile", Phone: "+260 966 555 444"})
	if m.Level != profiles.MatchStrong {
		t.Errorf("mobile not matched: %s", m.Level)
	}
}

// M5: undo survives an additive migration and a different session time zone.
func TestUndoSurvivesAddedColumnAndTimezone(t *testing.T) {
	db := setup(t)
	a := actorFor(t, db, tenantA, true)
	s := mkPerson(t, db, a, "Surv", "Ivor", "s@x.example", "", nil)
	m := mkPerson(t, db, a, "Surv", "Ivor", "m@x.example", "", nil)
	merge, err := profiles.MergePeople(db, a, s, m)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("ALTER TABLE contacts ADD COLUMN later_feature text").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("SET TIME ZONE 'Pacific/Auckland'").Error; err != nil {
		t.Fatal(err)
	}
	id, _ := uuid.Parse(merge.ID)
	if _, err := profiles.UndoMerge(db, a, id); err != nil {
		t.Fatalf("undo refused after additive migration / time zone: %v", err)
	}
}

// M6: undo is refused when the survivor received newer provenance.
func TestUndoBlockedByNewerProvenanceOnSurvivor(t *testing.T) {
	db := setup(t)
	a := actorFor(t, db, tenantA, true)
	s := mkPerson(t, db, a, "Surv", "Ivor", "s@x.example", "", nil)
	m := mkPerson(t, db, a, "Surv", "Ivor", "m@x.example", "", nil)
	merge, err := profiles.MergePeople(db, a, s, m)
	if err != nil {
		t.Fatal(err)
	}
	// an AI suggestion stored after the merge does not change the contact row
	if _, err := profiles.SaveFieldValue(db, a, profiles.EntityPerson, s, "title", "Late", profiles.SourceInput{Type: profiles.SourceCard, Status: profiles.StatusAISuggested, Confidence: 0.5, StoreOnly: true}); err != nil {
		t.Fatal(err)
	}
	id, _ := uuid.Parse(merge.ID)
	if _, err := profiles.UndoMerge(db, a, id); err == nil {
		t.Fatal("undo must be refused")
	}
}

// H5: duplicate checks are rate limited.
func TestDuplicateCheckRateLimit(t *testing.T) {
	u := uuid.New()
	now := time.Now()
	allowed := 0
	for i := 0; i < 100; i++ {
		if profiles.AllowDupCheck(u, now) {
			allowed++
		}
	}
	if allowed != 30 {
		t.Errorf("allowed %d checks in a minute, want 30", allowed)
	}
	if !profiles.AllowDupCheck(u, now.Add(2*time.Minute)) {
		t.Error("the window must reopen")
	}
	if !profiles.AllowDupCheck(uuid.New(), now) {
		t.Error("limits are per user")
	}
}

// H2b: a merged record's confirmed value beats the survivor's AI value.
func TestMergeConfirmedBeatsSurvivorAIValue(t *testing.T) {
	db := setup(t)
	a := actorFor(t, db, tenantA, true)
	s := mkPerson(t, db, a, "Same", "Name", "", "", nil)
	m := mkPerson(t, db, a, "Same", "Name", "", "", nil)
	profiles.SaveFieldValue(db, a, profiles.EntityPerson, s, "title", "AI Title", profiles.SourceInput{Type: profiles.SourceCard, Status: profiles.StatusAISuggested, Confidence: 0.9})
	profiles.SaveFieldValue(db, a, profiles.EntityPerson, m, "title", "Real Title", profiles.SourceInput{Type: profiles.SourceManual})
	if _, err := profiles.MergePeople(db, a, s, m); err != nil {
		t.Fatal(err)
	}
	var c models.Contact
	db.First(&c, "id = ?", s)
	if c.JobTitle != "Real Title" {
		t.Fatalf("survivor title %q, want the confirmed one", c.JobTitle)
	}
	var cur []models.ProfileFieldValue
	db.Where("entity_id = ? AND field = 'title' AND is_current", s).Find(&cur)
	if len(cur) != 1 || cur[0].Value != "Real Title" {
		t.Errorf("exactly one current title row, the confirmed one: %+v", cur)
	}
}

// M1: mixed concurrent link, job-change and merge operations never surface a deadlock.
func TestConcurrentLinkMergeOperationsDoNotDeadlock(t *testing.T) {
	db := setup(t)
	a := actorFor(t, db, tenantA, true)
	const n = 6
	cos := make([]uuid.UUID, n)
	ppl := make([]uuid.UUID, n)
	for i := 0; i < n; i++ {
		cos[i] = mkCompany(t, db, a, fmt.Sprintf("Concurrent Co %c", 'A'+i), fmt.Sprintf("co%c.example", 'a'+i))
		ppl[i] = mkPerson(t, db, a, fmt.Sprintf("Pers%c", 'A'+i), fmt.Sprintf("Zed%c", 'A'+i), "", "", &cos[i])
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	var errs []error
	note := func(err error) {
		if err != nil && profiles.IsDeadlock(err) {
			mu.Lock()
			errs = append(errs, err)
			mu.Unlock()
		}
	}
	for i := 0; i < n-1; i += 2 {
		i := i
		wg.Add(4)
		go func() { defer wg.Done(); _, err := profiles.MergeCompanies(db, a, cos[i], cos[i+1]); note(err) }()
		go func() { defer wg.Done(); _, err := profiles.MergePeople(db, a, ppl[i], ppl[i+1]); note(err) }()
		go func() {
			defer wg.Done()
			_, err := profiles.AddLink(db, a, profiles.LinkInput{ContactID: ppl[i], AccountID: cos[i+1]})
			note(err)
		}()
		go func() {
			defer wg.Done()
			_, err := profiles.ChangeJob(db, a, profiles.ChangeJobInput{ContactID: ppl[i+1], NewCompanyID: cos[i]})
			note(err)
		}()
	}
	wg.Wait()
	if len(errs) > 0 {
		t.Fatalf("deadlock surfaced: %v", errs[0])
	}
}

// M2: a link written while its company is being merged is moved with the merge, never left on the merged company.
func TestLinkVersusCompanyMergeRace(t *testing.T) {
	for round := 0; round < 5; round++ {
		db := setup(t)
		a := actorFor(t, db, tenantA, true)
		surv := mkCompany(t, db, a, "Survivor Co", "surv.example")
		gone := mkCompany(t, db, a, "Merged Co", "gone.example")
		p := mkPerson(t, db, a, "Race", "Person", "", "", nil)
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); profiles.AddLink(db, a, profiles.LinkInput{ContactID: p, AccountID: gone}) }()
		go func() { defer wg.Done(); profiles.MergeCompanies(db, a, surv, gone) }()
		wg.Wait()
		var stray int64
		db.Model(&models.PersonCompanyLink{}).Where("account_id = ? AND deleted_at IS NULL", gone).Count(&stray)
		if stray != 0 {
			t.Fatalf("round %d: %d links remain on the merged company", round, stray)
		}
	}
}

// M4: a later AI need is appended to an earlier AI need.
func TestAINeedAppendsToEarlierAINeed(t *testing.T) {
	db := setup(t)
	a := actorFor(t, db, tenantA, true)
	p := mkPerson(t, db, a, "Need", "Person", "", "", nil)
	ai := profiles.SourceInput{Type: profiles.SourceNote, Status: profiles.StatusAISuggested, Confidence: 0.8}
	profiles.SaveFieldValue(db, a, profiles.EntityPerson, p, "stated_needs", "40 solar pumps", ai)
	ai.Confidence = 0.9
	profiles.SaveFieldValue(db, a, profiles.EntityPerson, p, "stated_needs", "delivery by March", ai)
	var c models.Contact
	db.First(&c, "id = ?", p)
	if !strings.Contains(c.StatedNeeds, "40 solar pumps") || !strings.Contains(c.StatedNeeds, "delivery by March") {
		t.Fatalf("both needs must be kept, got %q", c.StatedNeeds)
	}
}

// L3: editing an email or phone to one another person has asks for confirmation.
func TestEditingToAnExistingEmailOrPhoneNeedsConfirmation(t *testing.T) {
	db := setup(t)
	a := actorFor(t, db, tenantA, true)
	mkPerson(t, db, a, "First", "Owner", "taken@x.example", "0977555666", nil)
	p := mkPerson(t, db, a, "Second", "Person", "", "", nil)
	for _, f := range []map[string]string{{"email": "taken@x.example"}, {"phone": "0977555666"}} {
		if _, err := profiles.UpdatePerson(db, a, p, profiles.UpdatePersonInput{Fields: f}); !errors.Is(err, profiles.ErrConflict) {
			t.Errorf("%v: want a conflict, got %v", f, err)
		}
	}
	if _, err := profiles.UpdatePerson(db, a, p, profiles.UpdatePersonInput{Fields: map[string]string{"email": "taken@x.example"}, ConfirmDuplicate: true}); err != nil {
		t.Errorf("a confirmed duplicate is saved: %v", err)
	}
	co := mkCompany(t, db, a, "Domain Owner Ltd", "owner.example")
	other := mkCompany(t, db, a, "Different Name Inc", "")
	if _, err := profiles.UpdateCompany(db, a, other, profiles.UpdateCompanyInput{Fields: map[string]string{"domain": "owner.example"}}); !errors.Is(err, profiles.ErrConflict) {
		t.Errorf("domain: want a conflict, got %v", err)
	}
	_ = co
}

// L6: links cannot start or end in the future.
func TestLinkDatesCannotBeInTheFuture(t *testing.T) {
	db := setup(t)
	a := actorFor(t, db, tenantA, true)
	co := mkCompany(t, db, a, "Future Co", "")
	p := mkPerson(t, db, a, "Future", "Person", "", "", nil)
	next := time.Now().AddDate(0, 0, 10)
	if _, err := profiles.AddLink(db, a, profiles.LinkInput{ContactID: p, AccountID: co, StartDate: &next}); !errors.Is(err, profiles.ErrInvalid) {
		t.Errorf("future start: %v", err)
	}
	past := time.Now().AddDate(0, 0, -30)
	l, err := profiles.AddLink(db, a, profiles.LinkInput{ContactID: p, AccountID: co, StartDate: &past})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := profiles.UpdateLink(db, a, l.ID, profiles.UpdateLinkInput{EndDate: &next}); !errors.Is(err, profiles.ErrInvalid) {
		t.Errorf("future end: %v", err)
	}
}

// M14: mobile, parent company, link titles and appended merge text all get provenance.
func TestProvenanceForMobileParentLinkTitleAndMergedText(t *testing.T) {
	db := setup(t)
	a := actorFor(t, db, tenantA, true)
	co := mkCompany(t, db, a, "Child Co", "")
	parent := mkCompany(t, db, a, "Parent Co", "")
	p := mkPerson(t, db, a, "Prov", "Person", "", "", nil)
	if _, err := profiles.UpdatePerson(db, a, p, profiles.UpdatePersonInput{Fields: map[string]string{"mobile": "0966111222"}}); err != nil {
		t.Fatal(err)
	}
	pid := parent.String()
	if _, err := profiles.UpdateCompany(db, a, co, profiles.UpdateCompanyInput{ParentID: &pid}); err != nil {
		t.Fatal(err)
	}
	title := "Buyer"
	if _, err := profiles.AddLink(db, a, profiles.LinkInput{ContactID: p, AccountID: co, Title: title}); err != nil {
		t.Fatal(err)
	}
	has := func(entity string, id uuid.UUID, like string) bool {
		var n int64
		db.Model(&models.ProfileFieldValue{}).Where("entity_type = ? AND entity_id = ? AND field LIKE ?", entity, id, like).Count(&n)
		return n > 0
	}
	if !has(profiles.EntityPerson, p, "mobile") || !has(profiles.EntityCompany, co, "parent_id") || !has(profiles.EntityPerson, p, "link_title:%") {
		t.Error("mobile, parent and link title need provenance rows")
	}
	s := mkPerson(t, db, a, "Merge", "Surv", "", "", nil)
	m := mkPerson(t, db, a, "Merge", "Gone", "", "", nil)
	profiles.UpdatePerson(db, a, s, profiles.UpdatePersonInput{Fields: map[string]string{"notes": "survivor note"}})
	profiles.UpdatePerson(db, a, m, profiles.UpdatePersonInput{Fields: map[string]string{"notes": "merged note"}})
	merge, err := profiles.MergePeople(db, a, s, m)
	if err != nil {
		t.Fatal(err)
	}
	var row models.ProfileFieldValue
	if err := db.Where("entity_id = ? AND field = 'notes' AND is_current", s).First(&row).Error; err != nil || row.SourceType != profiles.SourceMerge || !strings.Contains(row.Value, "merged note") {
		t.Fatalf("appended text needs a MERGE provenance row: %+v %v", row, err)
	}
	id, _ := uuid.Parse(merge.ID)
	if _, err := profiles.UndoMerge(db, a, id); err != nil {
		t.Fatalf("undo must still work: %v", err)
	}
	var n int64
	db.Model(&models.ProfileFieldValue{}).Where("source_type = ?", profiles.SourceMerge).Count(&n)
	if n != 0 {
		t.Error("undo must remove the merge's provenance rows")
	}
}

// N3: the startup backfill must finish on numbers like "+260 000 000 000".
func TestBackfillTerminatesOnTrunkZeroNumbers(t *testing.T) {
	db := setup(t)
	a := actorFor(t, db, tenantA, true)
	p := mkPerson(t, db, a, "Odd", "Number", "", "", nil)
	if err := db.Model(&models.Contact{}).Where("id = ?", p).UpdateColumns(map[string]interface{}{"mobile": "+260 000 000 000", "normalized_phone": "+260000000000", "normalized_mobile": ""}).Error; err != nil {
		t.Fatal(err)
	}
	q := mkPerson(t, db, a, "Other", "Number", "", "", nil)
	db.Model(&models.Contact{}).Where("id = ?", q).UpdateColumns(map[string]interface{}{"phone": "+260 (0)211 111 111", "normalized_phone": "+2600211111111"})
	done := make(chan error, 1)
	go func() { done <- profiles.Migrate(db, nil) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the backfill does not terminate")
	}
	var c models.Contact
	db.First(&c, "id = ?", q)
	if c.NormalizedPhone != "+260211111111" {
		t.Errorf("a backfilled number must normalise like a new one, got %s", c.NormalizedPhone)
	}
	if got := profiles.NormalizePhone("+260 0211 111 111"); got != "+260211111111" {
		t.Errorf("unbracketed trunk zero: %s", got)
	}
}

// N7: a masked user who creates a record that shares a contact detail with an existing one
// learns nothing, but a possible-duplicate record is queued for people who may see sensitive data.
func TestMaskedCreateQueuesPossibleDuplicateWithoutRevealingIt(t *testing.T) {
	db := setup(t)
	admin := actorFor(t, db, tenantA, true)
	masked := actorFor(t, db, tenantA, false)
	existing := mkPerson(t, db, admin, "Secret", "Holder", "holder@x.example", "0977444555", nil)

	withMatch, err := profiles.CreatePerson(db, masked, profiles.PersonInput{FirstName: "Unrelated", LastName: "Name", Phone: "0977444555"}, profiles.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	noMatch, err := profiles.CreatePerson(db, masked, profiles.PersonInput{FirstName: "Another", LastName: "Name", Phone: "0977000999"}, profiles.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if withMatch.Outcome != noMatch.Outcome || withMatch.Match.Level != noMatch.Match.Level || len(withMatch.Match.Candidates) != len(noMatch.Match.Candidates) {
		t.Fatalf("the creator must see identical answers: %+v vs %+v", withMatch, noMatch)
	}
	q, err := profiles.ListPossibleDuplicates(db, admin)
	if err != nil || len(q) != 1 || q[0].RecordID != *idOf(withMatch) || q[0].OtherID != existing {
		t.Fatalf("one queued duplicate for the reviewer expected: %v %+v", err, q)
	}
	if _, err := profiles.ListPossibleDuplicates(db, masked); err == nil {
		t.Error("a masked user must not read the queue")
	}
	if err := profiles.ResolvePossibleDuplicate(db, admin, q[0].ID, "dismiss", nil); err != nil {
		t.Fatal(err)
	}
	if q, _ := profiles.ListPossibleDuplicates(db, admin); len(q) != 0 {
		t.Error("a resolved entry leaves the open list")
	}
}

func idOf(r *profiles.CreateResult) *uuid.UUID { id := r.ID; return &id }
