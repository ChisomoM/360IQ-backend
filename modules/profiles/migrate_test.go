package profiles_test

import (
	"testing"

	"backend/internal/testdb"
	"backend/models"
	"backend/modules/profiles"

	"github.com/google/uuid"
)

// oldSchema is the accounts/contacts shape before ProfileIQ: contacts.account_id
// is NOT NULL and deleting an account cascades to its contacts.
const oldSchema = `
CREATE TABLE accounts (
	id uuid PRIMARY KEY, created_at timestamptz, updated_at timestamptz, deleted_at timestamptz,
	tenant_id text NOT NULL, name text NOT NULL, website text, phone text, email text, notes text
);
CREATE TABLE contacts (
	id uuid PRIMARY KEY, created_at timestamptz, updated_at timestamptz, deleted_at timestamptz,
	tenant_id text NOT NULL,
	account_id uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
	first_name text, last_name text, job_title text, department text, email text, phone text, mobile text, notes text
);`

func TestMigrationOfOldContactsBecomesFirstLinkAndIsIdempotent(t *testing.T) {
	db := testdb.NewBase(t)
	if err := db.Exec(oldSchema).Error; err != nil {
		t.Fatal(err)
	}
	acc1, acc2 := uuid.New(), uuid.New()
	for _, a := range []struct {
		id      uuid.UUID
		name    string
		website string
		tenant  string
	}{{acc1, "Mukuba Copper Ltd", "https://www.mukuba.example.com/", "t1"}, {acc2, "Other Co", "", "t2"}} {
		if err := db.Exec(`INSERT INTO accounts (id, created_at, updated_at, tenant_id, name, website) VALUES (?, now(), now(), ?, ?, ?)`, a.id, a.tenant, a.name, a.website).Error; err != nil {
			t.Fatal(err)
		}
	}
	c1, c2, c3 := uuid.New(), uuid.New(), uuid.New()
	ins := func(id, acc uuid.UUID, tenant, first, last, title, email, phone string, deleted bool) {
		del := "NULL"
		if deleted {
			del = "now()"
		}
		if err := db.Exec(`INSERT INTO contacts (id, created_at, updated_at, deleted_at, tenant_id, account_id, first_name, last_name, job_title, department, email, phone)
			VALUES (?, '2025-01-15 10:00:00+00', '2025-02-01 10:00:00+00', `+del+`, ?, ?, ?, ?, ?, 'Procurement', ?, ?)`, id, tenant, acc, first, last, title, email, phone).Error; err != nil {
			t.Fatal(err)
		}
	}
	ins(c1, acc1, "t1", "Bwalya", "Mwansa", "Head of Procurement", "Bwalya.Mwansa@Mukuba.example.com", "0977123456", false)
	ins(c2, acc2, "t2", "Chanda", "Phiri", "Buyer", "chanda@other.example.com", "260977654321", false)
	ins(c3, acc1, "t1", "Deleted", "Person", "Gone", "gone@example.com", "", true)

	var updatedBefore string
	db.Raw("SELECT updated_at::text FROM contacts WHERE id = ?", c1).Scan(&updatedBefore)

	for run := 1; run <= 2; run++ {
		if err := profiles.Migrate(db, nil); err != nil {
			t.Fatalf("migrate run %d: %v", run, err)
		}
		if n := count(t, db, &models.PersonCompanyLink{}, "1 = 1"); n != 2 {
			t.Fatalf("run %d: each live contact becomes one link, got %d", run, n)
		}
	}

	var l models.PersonCompanyLink
	if err := db.First(&l, "contact_id = ?", c1).Error; err != nil {
		t.Fatalf("link missing: %v", err)
	}
	if l.AccountID != acc1 || l.TenantID != "t1" || l.Title != "Head of Procurement" || l.Department != "Procurement" || !l.IsPrimary || l.EndDate != nil {
		t.Fatalf("link %+v", l)
	}
	if l.StartDate == nil || l.StartDate.Format("2006-01-02") != "2025-01-15" {
		t.Fatalf("start date should come from the contact's creation date, got %v", l.StartDate)
	}
	if n := count(t, db, &models.PersonCompanyLink{}, "contact_id = ?", c3); n != 0 {
		t.Fatal("deleted contacts get no link")
	}

	// the old pointer is kept as current-primary and is now nullable
	var nullable string
	db.Raw("SELECT is_nullable FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = 'contacts' AND column_name = 'account_id'").Scan(&nullable)
	if nullable != "YES" {
		t.Fatalf("contacts.account_id must be nullable, got %q", nullable)
	}
	var c models.Contact
	db.First(&c, "id = ?", c1)
	if c.AccountID == nil || *c.AccountID != acc1 {
		t.Fatalf("pointer kept: %+v", c.AccountID)
	}
	if c.NormalizedEmail != "bwalya.mwansa@mukuba.example.com" || c.NormalizedPhone != "+260977123456" || c.NormalizedName != "bwalya mwansa" {
		t.Fatalf("normalised columns not filled: %+v", c)
	}
	if c.ConsentStatus != "UNKNOWN" {
		t.Fatalf("new columns get defaults on old rows, got %q", c.ConsentStatus)
	}
	var updatedAfter string
	db.Raw("SELECT updated_at::text FROM contacts WHERE id = ?", c1).Scan(&updatedAfter)
	if updatedAfter != updatedBefore {
		t.Fatalf("the backfill must not touch updated_at: %s -> %s", updatedBefore, updatedAfter)
	}
	var a models.Account
	db.First(&a, "id = ?", acc1)
	if a.Domain != "mukuba.example.com" || a.NormalizedName != "mukuba copper" {
		t.Fatalf("account backfill: %+v", a)
	}

	// the migrated records are findable by the new matching
	m, err := profiles.MatchPerson(db, "t1", profiles.PersonMatchInput{FirstName: "B", LastName: "Mwansa", Email: "bwalya.mwansa@mukuba.example.com"})
	if err != nil || m.Level != profiles.MatchStrong || m.Candidates[0].CompanyName != "Mukuba Copper Ltd" {
		t.Fatalf("migrated contact should match by email: %v %+v", err, m)
	}
	mc, err := profiles.MatchCompany(db, "t1", profiles.CompanyMatchInput{Name: "Different Name", Website: "mukuba.example.com"})
	if err != nil || mc.Level != profiles.MatchStrong {
		t.Fatalf("migrated company should match by domain: %v %+v", err, mc)
	}

	// deleting a company never deletes people (hard delete: the FK now sets null)
	if err := db.Exec("DELETE FROM accounts WHERE id = ?", acc1).Error; err != nil {
		t.Fatalf("hard delete of an account must be possible: %v", err)
	}
	var survivors int64
	db.Model(&models.Contact{}).Unscoped().Where("id IN ?", []uuid.UUID{c1, c3}).Count(&survivors)
	if survivors != 2 {
		t.Fatalf("people must survive their company being deleted, got %d of 2", survivors)
	}
	var isNull bool
	db.Raw("SELECT account_id IS NULL FROM contacts WHERE id = ?", c1).Scan(&isNull)
	if !isNull {
		t.Fatal("the primary-company pointer must be cleared by the foreign key")
	}
	if n := count(t, db, &models.PersonCompanyLink{}, "contact_id = ?", c1); n != 1 {
		t.Fatal("history link stays")
	}
}
