package proposals_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"backend/internal/testdb"
	"backend/models"
	"backend/modules/profiles"
	"backend/modules/proposals"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

const tenant = "tenant-prop"

// fakeHook validates that content has no "bad" key, records what it applied,
// writes an audit row inside the approval transaction, and fails on demand.
type fakeHook struct {
	applied []string
	fail    error
}

func (h *fakeHook) Type() string       { return "test.role" }
func (h *fakeHook) Permission() string { return "test.review" }
func (h *fakeHook) Validate(c json.RawMessage) error {
	var m map[string]interface{}
	if err := json.Unmarshal(c, &m); err != nil {
		return err
	}
	if _, bad := m["bad"]; bad {
		return errors.New("bad is not allowed")
	}
	return nil
}
func (h *fakeHook) Apply(tx *gorm.DB, actor profiles.Actor, p *models.Proposal, final json.RawMessage) error {
	if err := tx.Create(&models.AuditLog{TenantBaseModel: models.TenantBaseModel{TenantID: actor.TenantID}, UserID: actor.UserID, Action: "HOOK_APPLIED", Resource: "test", ResourceID: p.ID.String()}).Error; err != nil {
		return err
	}
	if h.fail != nil {
		return h.fail
	}
	h.applied = append(h.applied, string(final))
	return nil
}

type env struct {
	db       *gorm.DB
	svc      *proposals.Service
	hook     *fakeHook
	reviewer profiles.Actor
	reader   profiles.Actor
	now      time.Time
}

func newEnv(t *testing.T) *env {
	t.Helper()
	db := testdb.NewBase(t)
	if err := proposals.Migrate(db); err != nil {
		t.Fatal(err)
	}
	if err := proposals.Migrate(db); err != nil {
		t.Fatalf("migrate twice: %v", err)
	}
	if err := db.AutoMigrate(&models.AgentStep{}); err != nil {
		t.Fatal(err)
	}
	reviewer := uuid.New()
	e := &env{db: db, hook: &fakeHook{}, now: time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)}
	e.svc = &proposals.Service{
		Sources:         []proposals.SourceText{proposals.SourcesByKind{proposals.EvidenceWeb: proposals.StepSource{}}},
		Now:             func() time.Time { return e.now },
		DeniedRetention: 30 * 24 * time.Hour,
		HasPermission: func(_ *gorm.DB, uid uuid.UUID, code string) (bool, error) {
			return uid == reviewer && code == "test.review", nil
		},
	}
	e.svc.RegisterHook(e.hook)
	e.reviewer = profiles.Actor{UserID: reviewer, TenantID: tenant}
	e.reader = profiles.Actor{UserID: uuid.New(), TenantID: tenant}
	return e
}

func (e *env) step(t *testing.T, tenantID, response string) uuid.UUID {
	t.Helper()
	s := models.AgentStep{TenantBaseModel: models.TenantBaseModel{TenantID: tenantID}, RunID: uuid.New(), Seq: 1, Kind: "SERVER_TOOL", Response: response, Sources: "[]", At: e.now}
	if err := e.db.Create(&s).Error; err != nil {
		t.Fatal(err)
	}
	return s.ID
}

func (e *env) proposal(stepID *uuid.UUID, fingerprint, quote string) proposals.NewProposal {
	subject := uuid.MustParse("11111111-1111-1111-1111-111111111111")
	return proposals.NewProposal{
		Type: "test.role", Feature: "research.company", SubjectKind: "ACCOUNT", SubjectID: &subject,
		Fingerprint: fingerprint, Summary: "Chipo Banda is the CFO",
		Content:    json.RawMessage(`{"name":"Chipo Banda","role":"CFO"}`),
		Confidence: 0.9, ConfidenceReason: "Named on the team page",
		Evidence: []proposals.Evidence{{Kind: proposals.EvidenceWeb, URL: "https://example.com/team", Quote: quote, StepID: stepID}},
		Model:    "claude-test",
	}
}

const page = `{"url":"https://example.com/team","text":"Our team.\n Chipo  Banda, Chief Financial Officer, joined in 2019."}`

func TestCreateValidatesQuotesAndMergesDuplicates(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	stepID := e.step(t, tenant, page)

	p, err := e.svc.Create(ctx, e.db, tenant, e.proposal(&stepID, "fp-1", "chipo banda, chief financial officer"))
	if err != nil {
		t.Fatal(err)
	}
	if p.Status != proposals.StatusProposed || p.Band != proposals.BandHigh {
		t.Errorf("status %s band %s", p.Status, p.Band)
	}
	if !strings.Contains(p.Warnings, proposals.WarnHighSingleSource) {
		t.Errorf("single-source warning expected: %s", p.Warnings)
	}

	// a quote that is not in the stored page is rejected
	if _, err := e.svc.Create(ctx, e.db, tenant, e.proposal(&stepID, "fp-2", "Chief Executive Officer")); !errors.Is(err, proposals.ErrInvalid) {
		t.Errorf("missing quote: %v", err)
	}
	// a step of another tenant is not readable: the quote becomes unchecked
	otherStep := e.step(t, "other-tenant", page)
	q, err := e.svc.Create(ctx, e.db, tenant, e.proposal(&otherStep, "fp-3", "Chief Executive Officer"))
	if err != nil || !strings.Contains(q.Warnings, "could not be checked") {
		t.Fatalf("other tenant's step: %v %v", err, q)
	}

	// the same fingerprint again merges new evidence into the first proposal
	dup := e.proposal(&stepID, "fp-1", "joined in 2019")
	dup.Evidence = append(dup.Evidence, proposals.Evidence{Kind: proposals.EvidenceWeb, URL: "https://news.example/item", Title: "News"})
	again, err := e.svc.Create(ctx, e.db, tenant, dup)
	if err != nil {
		t.Fatal(err)
	}
	if again.ID != p.ID {
		t.Fatalf("duplicate created a new row")
	}
	var ev []proposals.Evidence
	_ = json.Unmarshal([]byte(again.Evidence), &ev)
	if len(ev) != 3 {
		t.Errorf("merged evidence: %d", len(ev))
	}
	if strings.Contains(again.Warnings, proposals.WarnHighSingleSource) {
		t.Errorf("warnings recomputed after merge: %s", again.Warnings)
	}
	var n int64
	e.db.Model(&models.Proposal{}).Where("fingerprint = ?", "fp-1").Count(&n)
	if n != 1 {
		t.Errorf("rows for fp-1: %d", n)
	}

	// unknown type and hook validation
	bad := e.proposal(&stepID, "fp-4", "")
	bad.Type = "nobody.handles"
	if _, err := e.svc.Create(ctx, e.db, tenant, bad); !errors.Is(err, proposals.ErrNoHook) {
		t.Errorf("no hook: %v", err)
	}
	bad = e.proposal(&stepID, "fp-4", "")
	bad.Content = json.RawMessage(`{"bad":true}`)
	if _, err := e.svc.Create(ctx, e.db, tenant, bad); !errors.Is(err, proposals.ErrInvalid) {
		t.Errorf("hook validation: %v", err)
	}
}

func TestApproveEditAndAudit(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p, err := e.svc.Create(ctx, e.db, tenant, e.proposal(nil, "fp-a", ""))
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SaveEdit(e.db, e.reader, p.ID, json.RawMessage(`{"name":"x"}`)); !errors.Is(err, proposals.ErrForbidden) {
		t.Errorf("edit without permission: %v", err)
	}
	if err := e.svc.SaveEdit(e.db, e.reviewer, p.ID, json.RawMessage(`{"bad":1}`)); !errors.Is(err, proposals.ErrInvalid) {
		t.Errorf("edit fails hook validation: %v", err)
	}
	if err := e.svc.SaveEdit(e.db, e.reviewer, p.ID, json.RawMessage(`{"gender":"F"}`)); !errors.Is(err, proposals.ErrInvalid) {
		t.Errorf("edit with a protected attribute: %v", err)
	}
	if err := e.svc.SaveEdit(e.db, e.reviewer, p.ID, json.RawMessage(`{"name":"Chipo Banda","role":"Finance Director"}`)); err != nil {
		t.Fatal(err)
	}

	if _, err := e.svc.Approve(e.db, e.reader, p.ID, nil, ""); !errors.Is(err, proposals.ErrForbidden) {
		t.Errorf("approve without permission: %v", err)
	}
	// a failing hook rolls back everything, including what it wrote
	e.hook.fail = errors.New("profile write failed")
	if _, err := e.svc.Approve(e.db, e.reviewer, p.ID, nil, ""); err == nil {
		t.Fatal("approve with failing hook succeeded")
	}
	var applied int64
	e.db.Model(&models.AuditLog{}).Where("action = ?", "HOOK_APPLIED").Count(&applied)
	got, _ := e.svc.Get(e.db, e.reviewer, p.ID)
	if applied != 0 || got.Status != proposals.StatusProposed {
		t.Errorf("rollback: applied rows %d status %s", applied, got.Status)
	}
	e.hook.fail = nil

	done, err := e.svc.Approve(e.db, e.reviewer, p.ID, nil, "checked on LinkedIn")
	if err != nil {
		t.Fatal(err)
	}
	if done.Status != proposals.StatusApproved || done.DecidedBy == nil || *done.DecidedBy != e.reviewer.UserID || done.DecidedAt == nil {
		t.Errorf("decision fields: %+v", done)
	}
	if len(e.hook.applied) != 1 || !strings.Contains(e.hook.applied[0], "Finance Director") {
		t.Errorf("the edited content is applied: %v", e.hook.applied)
	}
	if _, err := e.svc.Approve(e.db, e.reviewer, p.ID, nil, ""); !errors.Is(err, proposals.ErrNotPending) {
		t.Errorf("second approve: %v", err)
	}
	var rows []models.AuditLog
	e.db.Where("resource = ?", proposals.AuditResource).Order("created_at").Find(&rows)
	if len(rows) != 2 || rows[0].Action != "PROPOSAL_EDIT" || rows[1].Action != "PROPOSAL_APPROVE" {
		t.Fatalf("audit rows: %+v", rows)
	}
	for _, r := range rows {
		if strings.Contains(r.Details, "Chipo") || strings.Contains(r.Details, "Finance") || strings.Contains(r.Details, "LinkedIn") {
			t.Errorf("audit details carry values: %s", r.Details)
		}
	}
}

func TestDenySuppressesAndPurge(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	stepID := e.step(t, tenant, page)
	p, err := e.svc.Create(ctx, e.db, tenant, e.proposal(&stepID, "fp-d", "Chipo Banda"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Deny(e.db, e.reviewer, p.ID, "  "); !errors.Is(err, proposals.ErrReasonEmpty) {
		t.Errorf("deny without reason: %v", err)
	}
	if _, err := e.svc.Deny(e.db, e.reader, p.ID, "wrong person"); !errors.Is(err, proposals.ErrForbidden) {
		t.Errorf("deny without permission: %v", err)
	}
	d, err := e.svc.Deny(e.db, e.reviewer, p.ID, "wrong person")
	if err != nil {
		t.Fatal(err)
	}
	if d.Status != proposals.StatusDenied || d.ExpiresAt == nil || !d.ExpiresAt.Equal(e.now.Add(30*24*time.Hour)) {
		t.Errorf("deny fields: %+v", d)
	}
	if _, err := e.svc.Create(ctx, e.db, tenant, e.proposal(&stepID, "fp-d", "Chipo Banda")); !errors.Is(err, proposals.ErrSuppressed) {
		t.Errorf("denied fingerprint: %v", err)
	}
	// another tenant is not suppressed by this tenant's denial (its own step is needed for the quote)
	if _, err := e.svc.Create(ctx, e.db, "tenant-two", e.proposal(nil, "fp-d", "")); err != nil {
		t.Errorf("other tenant: %v", err)
	}

	if n, err := e.svc.Purge(ctx, e.db); err != nil || n != 0 {
		t.Errorf("purge before retention: %d %v", n, err)
	}
	e.now = e.now.Add(31 * 24 * time.Hour)
	if n, err := e.svc.Purge(ctx, e.db); err != nil || n != 1 {
		t.Fatalf("purge: %d %v", n, err)
	}
	var row models.Proposal
	e.db.First(&row, "id = ?", p.ID)
	if row.Content != "null" || row.Summary != "" || row.Fingerprint != "fp-d" || row.Status != proposals.StatusDenied || row.PurgedAt == nil || row.SubjectID == nil {
		t.Errorf("purged row: %+v", row)
	}
	if strings.Contains(row.Evidence, "Chipo") || !strings.Contains(row.Evidence, "example.com/team") {
		t.Errorf("purged evidence: %s", row.Evidence)
	}
	if _, err := e.svc.Create(ctx, e.db, tenant, e.proposal(nil, "fp-d", "")); !errors.Is(err, proposals.ErrSuppressed) {
		t.Errorf("still suppressed after purge: %v", err)
	}
	if n, _ := e.svc.Purge(ctx, e.db); n != 0 {
		t.Errorf("purge is idempotent: %d", n)
	}
}

func TestSupersedeListAndGet(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	p, err := e.svc.Create(ctx, e.db, tenant, e.proposal(nil, "fp-s", ""))
	if err != nil {
		t.Fatal(err)
	}
	// a duplicate written outside Create (for example by an import)
	twin := *p
	twin.ID = uuid.Nil
	twin.CreatedAt = e.now.Add(time.Second)
	if err := e.db.Create(&twin).Error; err != nil {
		t.Fatal(err)
	}
	other, err := e.svc.Create(ctx, e.db, tenant, e.proposal(nil, "fp-other", ""))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.Approve(e.db, e.reviewer, p.ID, nil, ""); err != nil {
		t.Fatal(err)
	}
	var twinRow, otherRow models.Proposal
	e.db.First(&twinRow, "id = ?", twin.ID)
	e.db.First(&otherRow, "id = ?", other.ID)
	if twinRow.Status != proposals.StatusSuperseded || otherRow.Status != proposals.StatusProposed {
		t.Errorf("supersede: twin %s other %s", twinRow.Status, otherRow.Status)
	}

	rows, total, err := e.svc.List(e.db, e.reviewer, proposals.ListFilter{Status: proposals.StatusProposed})
	if err != nil || total != 1 || len(rows) != 1 || rows[0].ID != other.ID {
		t.Errorf("list proposed: %d %v %v", total, rows, err)
	}
	if rows, total, _ := e.svc.List(e.db, e.reader, proposals.ListFilter{}); total != 0 || len(rows) != 0 {
		t.Errorf("a user without the type's permission sees nothing: %d", total)
	}
	stranger := profiles.Actor{UserID: e.reviewer.UserID, TenantID: "tenant-two"}
	if _, total, _ := e.svc.List(e.db, stranger, proposals.ListFilter{}); total != 0 {
		t.Errorf("other tenant sees: %d", total)
	}
	if _, err := e.svc.Get(e.db, stranger, p.ID); !errors.Is(err, proposals.ErrNotFound) {
		t.Errorf("get across tenants: %v", err)
	}
	if _, err := e.svc.Get(e.db, e.reader, p.ID); !errors.Is(err, proposals.ErrNotFound) {
		t.Errorf("get without permission: %v", err)
	}
	if got, err := e.svc.Get(e.db, e.reviewer, p.ID); err != nil || got.Status != proposals.StatusApproved {
		t.Errorf("get: %v %v", got, err)
	}
}
