package tenantmove

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"backend/db"
	"backend/internal/llm"
	"backend/internal/testdb"
	"backend/models"
	"backend/modules/agents"
	"backend/modules/captures"
	"backend/modules/docknow"
	"backend/modules/profiles"
	"backend/modules/proposals"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

const (
	oldID = "360iq"
	newID = "0b9e4c1d-7a52-4f3e-9d86-2c5a1f7e4b90"
)

func TestValidate(t *testing.T) {
	good := uuid.NewString()
	for _, c := range []struct{ old, new string }{
		{"", good}, {" 360iq", good}, {"360iq", "acme"}, {"360iq", strings.ToUpper(good)},
		{"360iq", "{" + good + "}"}, {"360iq", uuid.Nil.String()}, {good, good},
	} {
		if err := Validate(c.old, c.new); !errors.Is(err, ErrInvalidID) {
			t.Errorf("Validate(%q, %q) = %v, want ErrInvalidID", c.old, c.new, err)
		}
	}
	if err := Validate("360iq", good); err != nil {
		t.Errorf("valid ids refused: %v", err)
	}
}

type fixture struct {
	db     *gorm.DB
	store  *fakeStore
	record string // the old tenant's tenants.id
	other  string // a second tenant that must not change
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found")
		}
		dir = parent
	}
}

// setup builds a database with the real migrations (the same calls as
// main.go) and seeds the old tenant and another tenant.
func setup(t *testing.T) *fixture {
	t.Helper()
	gdb := testdb.OpenProduction(t)
	// the SQL migrations are read from db/migrations relative to the working directory
	t.Chdir(moduleRoot(t))
	log := zap.NewNop().Sugar()
	if err := db.RunMigrations(gdb, log); err != nil {
		t.Fatalf("RunMigrations: %v", err)
	}
	if err := profiles.Migrate(gdb, log); err != nil {
		t.Fatalf("profiles: %v", err)
	}
	if err := captures.Migrate(gdb); err != nil {
		t.Fatalf("captures: %v", err)
	}
	if err := llm.Migrate(gdb); err != nil {
		t.Fatalf("llm: %v", err)
	}
	if err := agents.Migrate(context.Background(), gdb, ""); err != nil {
		t.Fatalf("agents: %v", err)
	}
	if err := proposals.Migrate(gdb); err != nil {
		t.Fatalf("proposals: %v", err)
	}
	if err := docknow.Migrate(gdb); err != nil {
		t.Fatalf("docknow: %v", err)
	}

	f := &fixture{db: gdb, store: newFakeStore(), record: uuid.NewString(), other: uuid.NewString()}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
	must(gdb.Create(&models.Tenant{BaseModel: models.BaseModel{ID: uuid.MustParse(f.record)}, Name: "360IQ", Status: "active", Type: "company", Config: `{"branding":{"logo_url":"logos/tenants/360iq/x.png"}}`, Features: "{}"}).Error)
	must(gdb.Create(&models.Tenant{BaseModel: models.BaseModel{ID: uuid.MustParse(f.other)}, Name: "Other Co", Status: "active", Type: "company", Config: "{}", Features: "{}"}).Error)

	for _, tenant := range []string{oldID, f.other} {
		admin := testdb.User(t, gdb, tenant, "super_admin")
		testdb.User(t, gdb, tenant, "user")
		perm := models.Permission{TenantID: tenant, Code: "documents.read"}
		must(gdb.Create(&perm).Error)
		if tenant == f.other {
			// role_permissions.tenant_id is a uuid with a foreign key to tenants(id)
			var role models.Role
			must(gdb.Where("tenant_id = ? AND slug = ?", tenant, "super_admin").First(&role).Error)
			must(gdb.Exec(`INSERT INTO role_permissions (role_id, permission_id, tenant_id) VALUES (?, ?, ?)`, role.ID, perm.ID, tenant).Error)
		}
		bucket := tenant
		must(gdb.Create(&models.Document{TenantBaseModel: models.TenantBaseModel{TenantID: tenant}, OwnerID: admin.ID, CreatedByID: admin.ID,
			Title: "Policy", DocumentType: "policy", FilePath: "documents/a.pdf", FileName: "a.pdf",
			FileURL: "http://minio:9000/" + bucket + "/documents/a.pdf?X-Amz-Expires=86400"}).Error)
		must(gdb.Create(&models.AuditLog{TenantBaseModel: models.TenantBaseModel{TenantID: tenant}, UserID: admin.ID, Action: "LOGIN",
			Details: fmt.Sprintf(`{"tenant_id":%q}`, tenant)}).Error)
		must(gdb.Create(&models.OnboardingRequest{TenantID: tenant, CompanyName: "Company", CompanyType: "company", RegistrationNumber: "PACRA-1",
			Location: "x", District: "x", Province: "x", ContactEmail: "x@example.com", ContactPhone: "x", State: "ACTIVE"}).Error)
		must(gdb.Create(&models.AgentRun{TenantBaseModel: models.TenantBaseModel{TenantID: tenant}, Agent: "test", Feature: "test",
			Status: "SUCCEEDED", StartedBy: admin.ID, Spent: "{}", Budget: "{}"}).Error)
		must(gdb.Exec(`INSERT INTO river_job (args, kind, max_attempts) VALUES (?::jsonb, 'tenantmove_test', 1)`,
			fmt.Sprintf(`{"tenant_id":%q,"n":1}`, tenant)).Error)
	}
	// the onboarding backfill also wrote a start-up record under the tenant record's id
	must(gdb.Create(&models.OnboardingRequest{TenantID: f.record, CompanyName: "360IQ", CompanyType: "company", RegistrationNumber: PreOnboarding,
		Location: "x", District: "x", Province: "x", ContactEmail: "", ContactPhone: "x", State: "ACTIVE"}).Error)

	f.store.put(oldID, "documents/a.pdf", []byte("aaa"))
	f.store.put(oldID, "departments/d1/b.png", []byte("bbbbb"))
	f.store.put(f.other, "documents/a.pdf", []byte("other"))
	return f
}

// fingerprint is the state the move may change: every tenant_id value with its
// row count, the tenants ids, the foreign keys, job arguments and onboarding records.
func (f *fixture) fingerprint(t *testing.T) []string {
	t.Helper()
	var out []string
	var cols []struct{ TableName string }
	f.db.Raw(`SELECT table_name FROM information_schema.columns WHERE table_schema = 'public' AND column_name = 'tenant_id' ORDER BY 1`).Scan(&cols)
	for _, c := range cols {
		var rows []struct {
			V string
			N int64
		}
		f.db.Raw(fmt.Sprintf(`SELECT tenant_id::text AS v, COUNT(*) AS n FROM %s GROUP BY 1 ORDER BY 1`, quoteIdent(c.TableName))).Scan(&rows)
		for _, r := range rows {
			out = append(out, fmt.Sprintf("%s=%s:%d", c.TableName, r.V, r.N))
		}
	}
	var extra []string
	f.db.Raw(`SELECT id::text FROM tenants ORDER BY 1`).Scan(&extra)
	out = append(out, extra...)
	extra = nil
	f.db.Raw(`SELECT conname || ' ' || pg_get_constraintdef(oid) FROM pg_constraint WHERE contype = 'f' ORDER BY 1`).Scan(&extra)
	out = append(out, extra...)
	extra = nil
	f.db.Raw(`SELECT args::text FROM river_job ORDER BY id`).Scan(&extra)
	out = append(out, extra...)
	extra = nil
	f.db.Raw(`SELECT tenant_id || ' ' || registration_number FROM onboarding_requests ORDER BY 1`).Scan(&extra)
	out = append(out, extra...)
	sort.Strings(out)
	return out
}

// otherOnly keeps the fingerprint lines of the other tenant.
func otherOnly(fp []string, other string) []string {
	var out []string
	for _, l := range fp {
		if strings.Contains(l, other) {
			out = append(out, l)
		}
	}
	return out
}

func (f *fixture) run(t *testing.T, apply bool, mod func(*Options)) (*Report, error) {
	t.Helper()
	opts := Options{OldID: oldID, NewID: newID, Apply: apply, Store: f.store}
	if mod != nil {
		mod(&opts)
	}
	var sb strings.Builder
	opts.Out = &sb
	rep, err := Run(context.Background(), f.db, opts)
	rep.Write(&sb)
	t.Log(sb.String())
	return rep, err
}

func colCount(rep *Report, table, col string) ColumnCount {
	for _, c := range rep.Columns {
		if c.Table == table && c.Column == col {
			return c
		}
	}
	return ColumnCount{}
}

func hasFinding(rep *Report, table, col, what string) bool {
	for _, f := range rep.Findings {
		if f.Table == table && f.Column == col && strings.Contains(f.What, what) {
			return true
		}
	}
	return false
}

func TestDryRunChangesNothing(t *testing.T) {
	f := setup(t)
	before := f.fingerprint(t)
	oldFiles := f.store.snapshot(oldID)

	rep, err := f.run(t, false, nil)
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if rep.Applied || rep.State != StateReady {
		t.Errorf("applied %v state %q", rep.Applied, rep.State)
	}
	if got := colCount(rep, "users", "tenant_id"); got.Old != 2 || got.New != 0 {
		t.Errorf("users count %+v", got)
	}
	if got := colCount(rep, "onboarding_requests", "tenant_id"); got.Old != 1 || got.Record != 1 {
		t.Errorf("onboarding count %+v", got)
	}
	if colCount(rep, "agent_runs", "tenant_id").Old != 1 || colCount(rep, "role_permissions", "tenant_id").Table == "" {
		t.Error("agent_runs or role_permissions not found in the catalogue")
	}
	if rep.RecordID != f.record || rep.RecordMatchedBy != "name" {
		t.Errorf("record %q by %q", rep.RecordID, rep.RecordMatchedBy)
	}
	if !rep.OnboardingDuplicate || rep.RiverJobs != 1 || len(rep.ForeignKeys) == 0 {
		t.Errorf("duplicate %v jobs %d fks %d", rep.OnboardingDuplicate, rep.RiverJobs, len(rep.ForeignKeys))
	}
	if rep.Files.OldObjects != 2 || rep.Files.OldBytes != 8 || rep.Files.NewExists {
		t.Errorf("files %+v", rep.Files)
	}
	if !hasFinding(rep, "documents", "file_url", "path segment") || !hasFinding(rep, "audit_logs", "details", "quoted") ||
		!hasFinding(rep, "tenants", "config", "path segment") {
		t.Errorf("expected findings missing: %+v", rep.Findings)
	}
	if after := f.fingerprint(t); !reflect.DeepEqual(before, after) {
		t.Errorf("dry run changed the database:\nbefore %v\nafter  %v", before, after)
	}
	if !reflect.DeepEqual(oldFiles, f.store.snapshot(oldID)) {
		t.Error("dry run changed the old bucket")
	}
	if ok, _ := f.store.BucketExists(context.Background(), newID); ok {
		t.Error("dry run created the new bucket")
	}
}

func TestApplyMovesEverything(t *testing.T) {
	f := setup(t)
	before := f.fingerprint(t)
	oldFiles := f.store.snapshot(oldID)

	rep, err := f.run(t, true, nil)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if !rep.Applied || colCount(rep, "users", "tenant_id").Moved != 2 || rep.RiverJobsMoved != 1 {
		t.Errorf("applied %v users moved %d jobs %d", rep.Applied, colCount(rep, "users", "tenant_id").Moved, rep.RiverJobsMoved)
	}

	// the other tenant is untouched
	if a, b := otherOnly(before, f.other), otherOnly(f.fingerprint(t), f.other); !reflect.DeepEqual(a, b) {
		t.Errorf("other tenant changed:\nbefore %v\nafter  %v", a, b)
	}
	// the tenant record has the new id; the start-up duplicate is gone
	var id string
	f.db.Raw(`SELECT id::text FROM tenants WHERE name = '360IQ'`).Scan(&id)
	if id != newID {
		t.Errorf("tenant record id %q", id)
	}
	var regs []string
	f.db.Raw(`SELECT registration_number FROM onboarding_requests WHERE tenant_id = ?`, newID).Scan(&regs)
	if !reflect.DeepEqual(regs, []string{"PACRA-1"}) {
		t.Errorf("onboarding records for the new id: %v", regs)
	}
	// users still match their roles through the composite key
	var n int64
	f.db.Raw(`SELECT COUNT(*) FROM users u JOIN roles r ON r.tenant_id = u.tenant_id AND r.slug = u.role_slug WHERE u.tenant_id = ?`, newID).Scan(&n)
	if n != 2 {
		t.Errorf("users joined to roles under the new id: %d", n)
	}
	// the new tenant can hold role grants now (uuid column with a foreign key to tenants)
	if err := f.db.Exec(`INSERT INTO role_permissions (role_id, permission_id, tenant_id)
		SELECT r.id, p.id, ? FROM roles r JOIN permissions p ON p.tenant_id = r.tenant_id WHERE r.tenant_id = ? AND r.slug = 'super_admin'`, newID, newID).Error; err != nil {
		t.Errorf("role grant for the new id: %v", err)
	}
	// the same foreign keys exist
	var fkBefore, fkAfter []string
	for _, l := range before {
		if strings.Contains(l, "FOREIGN KEY") {
			fkBefore = append(fkBefore, l)
		}
	}
	for _, l := range f.fingerprint(t) {
		if strings.Contains(l, "FOREIGN KEY") {
			fkAfter = append(fkAfter, l)
		}
	}
	if len(fkBefore) == 0 || !reflect.DeepEqual(fkBefore, fkAfter) {
		t.Errorf("foreign keys differ:\nbefore %v\nafter  %v", fkBefore, fkAfter)
	}
	// files: copied, old bucket untouched
	if !reflect.DeepEqual(f.store.snapshot(newID), oldFiles) || !reflect.DeepEqual(f.store.snapshot(oldID), oldFiles) || !rep.Files.Verified {
		t.Errorf("files: new %v old %v", f.store.snapshot(newID), f.store.snapshot(oldID))
	}

	// catalogue check, independent of the code under test: no text column
	// equals the old id or the record's old id, no uuid column holds the record's old id
	var cols []struct{ TableName, ColumnName, DataType string }
	f.db.Raw(`SELECT c.table_name, c.column_name, c.data_type FROM information_schema.columns c
		JOIN information_schema.tables t ON t.table_schema = c.table_schema AND t.table_name = c.table_name AND t.table_type = 'BASE TABLE'
		WHERE c.table_schema = 'public' AND c.data_type IN ('text', 'character varying', 'character', 'uuid')`).Scan(&cols)
	if len(cols) < 50 {
		t.Fatalf("catalogue check found only %d columns", len(cols))
	}
	for _, c := range cols {
		var hits int64
		q := fmt.Sprintf(`SELECT COUNT(*) FROM %s WHERE %s::text IN (?, ?)`, quoteIdent(c.TableName), quoteIdent(c.ColumnName))
		if err := f.db.Raw(q, oldID, f.record).Scan(&hits).Error; err != nil {
			t.Fatalf("catalogue check %s.%s: %v", c.TableName, c.ColumnName, err)
		}
		if hits > 0 {
			t.Errorf("%s.%s still holds the old id in %d rows", c.TableName, c.ColumnName, hits)
		}
	}
	var jobs int64
	f.db.Raw(`SELECT COUNT(*) FROM river_job WHERE args->>'tenant_id' = ?`, newID).Scan(&jobs)
	if jobs != 1 {
		t.Errorf("jobs under the new id: %d", jobs)
	}

	// a second run finds the move done and only checks the files
	rep2, err := f.run(t, true, nil)
	if err != nil || rep2.State != StateDone || rep2.Files.Copied != 0 || !rep2.Files.Verified {
		t.Errorf("rerun: err %v state %q copied %d verified %v", err, rep2.State, rep2.Files.Copied, rep2.Files.Verified)
	}
}

func TestFailedTransactionRollsBack(t *testing.T) {
	f := setup(t)
	before := f.fingerprint(t)
	oldFiles := f.store.snapshot(oldID)

	boom := errors.New("simulated failure before commit")
	_, err := f.run(t, true, func(o *Options) { o.beforeCommit = func(*gorm.DB) error { return boom } })
	if !errors.Is(err, boom) {
		t.Fatalf("err %v, want the simulated failure", err)
	}
	if after := f.fingerprint(t); !reflect.DeepEqual(before, after) {
		t.Errorf("rollback left changes:\nbefore %v\nafter  %v", before, after)
	}
	if !reflect.DeepEqual(oldFiles, f.store.snapshot(oldID)) {
		t.Error("old bucket changed")
	}
	// rerun completes; the files are already there
	rep, err := f.run(t, true, nil)
	if err != nil || !rep.Applied || rep.Files.Copied != 0 {
		t.Fatalf("rerun: err %v applied %v copied %d", err, rep.Applied, rep.Files.Copied)
	}
}

func TestFailedFileCopyLeavesDatabase(t *testing.T) {
	f := setup(t)
	before := f.fingerprint(t)
	f.store.failAfter = 1

	_, err := f.run(t, true, nil)
	if !errors.Is(err, ErrFiles) {
		t.Fatalf("err %v, want ErrFiles", err)
	}
	if after := f.fingerprint(t); !reflect.DeepEqual(before, after) {
		t.Error("database changed after a failed file copy")
	}
	f.store.failAfter = 0
	rep, err := f.run(t, true, nil)
	if err != nil || !rep.Applied || rep.Files.Copied != 1 {
		t.Fatalf("rerun: err %v applied %v copied %d", err, rep.Applied, rep.Files.Copied)
	}
}

func TestRefusals(t *testing.T) {
	f := setup(t)
	before := f.fingerprint(t)
	ctx := context.Background()
	refuse := func(name string, want error, apply bool, mod func(*Options)) {
		t.Helper()
		_, err := f.run(t, apply, mod)
		if !errors.Is(err, want) {
			t.Errorf("%s: err %v, want %v", name, err, want)
		}
	}

	// the new id already has rows
	var u models.User
	f.db.Where("tenant_id = ?", oldID).First(&u)
	f.db.Create(&models.AuditLog{TenantBaseModel: models.TenantBaseModel{TenantID: newID}, UserID: u.ID, Action: "X"})
	refuse("rows under new id, dry run", ErrNewInUse, false, nil)
	refuse("rows under new id, apply", ErrNewInUse, true, nil)
	f.db.Exec(`DELETE FROM audit_logs WHERE tenant_id = ?`, newID)

	// a tenant record already has the new id
	f.db.Create(&models.Tenant{BaseModel: models.BaseModel{ID: uuid.MustParse(newID)}, Name: "Someone", Config: "{}", Features: "{}"})
	refuse("record with new id", ErrNewInUse, true, nil)
	f.db.Exec(`DELETE FROM tenants WHERE id = ?`, newID)

	// the new id appears in some other column
	f.db.Exec(`UPDATE tenants SET config = ? WHERE id = ?`, `{"note":"`+newID+`"}`, f.other)
	refuse("new id in another column", ErrNewInUse, true, nil)
	f.db.Exec(`UPDATE tenants SET config = '{}' WHERE id = ?`, f.other)

	// the new bucket holds a file that is not from the old bucket
	f.store.put(newID, "stray.txt", []byte("x"))
	refuse("foreign object", ErrNewInUse, true, nil)
	delete(f.store.buckets, newID)

	// a second matching record
	f.db.Create(&models.Tenant{Name: "360iq", Config: "{}", Features: "{}"})
	refuse("two records", ErrAmbiguous, true, nil)
	f.db.Exec(`DELETE FROM tenants WHERE name = '360iq'`)

	// the record id's onboarding entry is a real one, so the two would clash
	f.db.Exec(`UPDATE onboarding_requests SET registration_number = 'PACRA-2' WHERE tenant_id = ?`, f.record)
	refuse("onboarding clash", ErrConflict, true, nil)
	f.db.Exec(`UPDATE onboarding_requests SET registration_number = ? WHERE tenant_id = ?`, PreOnboarding, f.record)

	refuse("no file store", ErrNoStore, true, func(o *Options) { o.Store = nil })
	refuse("nothing to move", ErrNothingToMove, true, func(o *Options) { o.OldID = "nobody-here" })
	refuse("not a uuid", ErrInvalidID, true, func(o *Options) { o.NewID = "acme" })

	if after := f.fingerprint(t); !reflect.DeepEqual(before, after) {
		t.Errorf("a refused run changed the database:\nbefore %v\nafter  %v", before, after)
	}
	if ok, _ := f.store.BucketExists(ctx, newID); ok {
		t.Error("a refused run created the new bucket")
	}
}
