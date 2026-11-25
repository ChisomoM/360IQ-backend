package profiles_test

import (
	"fmt"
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
