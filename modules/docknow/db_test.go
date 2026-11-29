package docknow

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"backend/internal/llm/llmtest"
	"backend/internal/testdb"
	"backend/models"
	"backend/modules/profiles"
	"backend/modules/proposals"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

const tenant = "tenant-docs"

type memFiles struct {
	mu    sync.Mutex
	files map[string][]byte
	reads int
}

func (m *memFiles) Read(_ context.Context, tenantID, path string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reads++
	b, ok := m.files[tenantID+"/"+path]
	if !ok {
		return nil, errors.New("no such file")
	}
	return b, nil
}

func setup(t *testing.T) (*gorm.DB, *memFiles) {
	t.Helper()
	db := testdb.NewBase(t)
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate twice: %v", err)
	}
	return db, &memFiles{files: map[string][]byte{}}
}

func actorFor(u models.User) profiles.Actor {
	return profiles.Actor{UserID: u.ID, TenantID: u.TenantID, User: &u}
}

func mkDoc(t *testing.T, db *gorm.DB, files *memFiles, owner models.User, title, visibility, path string, data []byte) models.Document {
	t.Helper()
	d := models.Document{
		TenantBaseModel: models.TenantBaseModel{TenantID: tenant},
		OwnerID:         owner.ID, CreatedByID: owner.ID, Title: title, DocumentType: "report",
		FilePath: path, FileName: path, VisibilityLevel: visibility, Status: "active", Version: 1,
	}
	if err := db.Create(&d).Error; err != nil {
		t.Fatalf("create document: %v", err)
	}
	files.files[tenant+"/"+path] = data
	return d
}

func TestExtractTextPDFAndRead(t *testing.T) {
	db, files := setup(t)
	owner := testdb.User(t, db, tenant, "user")
	doc := mkDoc(t, db, files, owner, "Supply contract", "department", "documents/a.pdf",
		makePDF([]string{"Zambezi supply contract page one", "Payment within thirty days"}))
	s := &Service{Files: files}
	a := actorFor(owner)
	ctx := context.Background()

	if err := s.EnsureExtracted(ctx, db, a, doc.ID); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	if err := s.EnsureExtracted(ctx, db, a, doc.ID); err != nil {
		t.Fatalf("ensure again: %v", err)
	}
	if files.reads != 1 {
		t.Fatalf("second ensure must not read the file again, reads=%d", files.reads)
	}
	pages, err := s.ReadPages(ctx, db, a, doc.ID, 1, 10)
	if err != nil || len(pages) != 2 {
		t.Fatalf("read pages: %v %d", err, len(pages))
	}
	if !strings.Contains(pages[1].Text, "thirty") || pages[1].Page != 2 || pages[1].Version != 1 {
		t.Fatalf("page 2: %+v", pages[1])
	}
	var row models.DocumentPage
	db.Where("document_id = ? AND page = 1", doc.ID).First(&row)
	if row.Method != MethodPDFText || len(row.FileHash) != 64 {
		t.Fatalf("stored row: method=%q hash=%q", row.Method, row.FileHash)
	}

	// Text for quote checks.
	id := doc.ID
	txt, ok, err := s.Text(ctx, db, tenant, proposals.Evidence{Kind: proposals.EvidenceDocument, DocumentID: &id, Page: 2})
	if err != nil || !ok || !strings.Contains(txt, "thirty") {
		t.Fatalf("text page 2: %q %v %v", txt, ok, err)
	}
	txt, ok, _ = s.Text(ctx, db, tenant, proposals.Evidence{Kind: proposals.EvidenceDocument, DocumentID: &id})
	if !ok || !strings.Contains(txt, "Zambezi") || !strings.Contains(txt, "thirty") {
		t.Fatalf("whole document: %q %v", txt, ok)
	}
	_, ok, _ = s.Text(ctx, db, tenant, proposals.Evidence{Kind: proposals.EvidenceDocument, DocumentID: &id, Page: 7})
	if !ok {
		t.Fatal("missing page of an extracted version must report text available (so the quote fails)")
	}
	_, ok, _ = s.Text(ctx, db, "other-tenant", proposals.Evidence{Kind: proposals.EvidenceDocument, DocumentID: &id})
	if ok {
		t.Fatal("other tenant must not see the text")
	}
	_, ok, _ = s.Text(ctx, db, tenant, proposals.Evidence{Kind: proposals.EvidenceWeb, URL: "https://example.com"})
	if ok {
		t.Fatal("web evidence is not ours")
	}
}

func TestExtractScannedPDFNatively(t *testing.T) {
	db, files := setup(t)
	owner := testdb.User(t, db, tenant, "user")
	doc := mkDoc(t, db, files, owner, "Scan", "public", "documents/scan.pdf", makePDF([]string{"", ""}))
	fake := llmtest.New()
	fake.Push(nativeReply(nativePage{1, "Board minutes, Lusaka"}, nativePage{2, "Resolved: approve budget"}), nil)
	s := &Service{Files: files, LLM: fake}
	if err := s.EnsureExtracted(context.Background(), db, actorFor(owner), doc.ID); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	pages, err := s.ReadPages(context.Background(), db, actorFor(owner), doc.ID, 1, 2)
	if err != nil || len(pages) != 2 || pages[1].Text != "Resolved: approve budget" {
		t.Fatalf("pages: %v %+v", err, pages)
	}
	var row models.DocumentPage
	db.Where("document_id = ? AND page = 2", doc.ID).First(&row)
	if row.Method != MethodNative {
		t.Fatalf("method %q", row.Method)
	}
	if reqs := fake.Requests(); len(reqs) != 1 || reqs[0].Meta.UserID == nil || *reqs[0].Meta.UserID != owner.ID {
		t.Fatal("want one native call attributed to the user")
	}
}

func TestMixedPDFTypedAtUploadScannedOnRead(t *testing.T) {
	db, files := setup(t)
	owner := testdb.User(t, db, tenant, "user")
	doc := mkDoc(t, db, files, owner, "Mixed", "public", "documents/mixed.pdf",
		makePDF([]string{"Zambezi supply contract page one", "", "Payment within thirty days"}))
	fake := llmtest.New()
	s := &Service{Files: files, LLM: fake}
	ctx, a := context.Background(), actorFor(owner)

	// at upload: typed pages only, no model call
	if err := s.ExtractTyped(ctx, db, tenant, doc.ID); err != nil {
		t.Fatalf("extract typed: %v", err)
	}
	c, err := s.Counts(ctx, db, a, doc.ID)
	if err != nil || c != (PageCounts{Total: 3, Typed: 2, Scanned: 1, Pending: 1}) {
		t.Fatalf("counts after upload: %+v %v", c, err)
	}
	if len(fake.Requests()) != 0 {
		t.Fatal("the model must not be called at upload")
	}
	hits, err := s.Search(ctx, db, a, "Zambezi", 10)
	if err != nil || len(hits) != 1 {
		t.Fatalf("typed text is searchable at once: %v %+v", err, hits)
	}
	id := doc.ID
	if _, ok, _ := s.Text(ctx, db, tenant, proposals.Evidence{Kind: proposals.EvidenceDocument, DocumentID: &id, Page: 2}); ok {
		t.Fatal("an unread page has no checkable text")
	}

	// first read: only the scanned page goes to the model
	fake.Push(nativeReply(nativePage{2, "Signed in Lusaka"}), nil)
	pages, err := s.ReadPages(ctx, db, a, doc.ID, 1, 3)
	if err != nil || len(pages) != 3 || pages[1].Text != "Signed in Lusaka" {
		t.Fatalf("read: %v %+v", err, pages)
	}
	c, _ = s.Counts(ctx, db, a, doc.ID)
	if c != (PageCounts{Total: 3, Typed: 2, Scanned: 1}) || len(fake.Requests()) != 1 {
		t.Fatalf("counts after read: %+v, calls %d", c, len(fake.Requests()))
	}
}

func TestUnsupportedAndPlainText(t *testing.T) {
	db, files := setup(t)
	owner := testdb.User(t, db, tenant, "user")
	archive := mkDoc(t, db, files, owner, "Archive", "public", "documents/files.zip", []byte("PK"))
	s := &Service{Files: files}
	if err := s.EnsureExtracted(context.Background(), db, profiles.Actor{TenantID: tenant}, archive.ID); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("zip: want ErrUnsupported, got %v", err)
	}
	txt := mkDoc(t, db, files, owner, "Notes", "public", "documents/notes.txt", []byte("Meeting with Copperbelt Mining"))
	// A system actor (no user) may extract.
	if err := s.EnsureExtracted(context.Background(), db, profiles.Actor{TenantID: tenant}, txt.ID); err != nil {
		t.Fatalf("txt: %v", err)
	}
	pages, err := s.ReadPages(context.Background(), db, actorFor(owner), txt.ID, 1, 1)
	if err != nil || len(pages) != 1 || pages[0].Text != "Meeting with Copperbelt Mining" {
		t.Fatalf("txt pages: %v %+v", err, pages)
	}
}

func TestSearchVisibilityAndLatestVersion(t *testing.T) {
	db, files := setup(t)
	other := testdb.User(t, db, tenant, "user")
	me := testdb.User(t, db, tenant, "user")
	admin := testdb.User(t, db, tenant, "super_admin")
	s := &Service{Files: files}
	ctx := context.Background()
	sys := profiles.Actor{TenantID: tenant}

	public := mkDoc(t, db, files, other, "Public report", "public", "documents/p.txt", []byte("The Zambezi river project report"))
	hidden := mkDoc(t, db, files, other, "Department memo", "department", "documents/h.txt", []byte("Zambezi pricing kept inside the department"))
	mine := mkDoc(t, db, files, me, "My draft", "restricted", "documents/m.txt", []byte("My notes on Zambezi contracts"))
	for _, d := range []models.Document{public, hidden, mine} {
		if err := s.EnsureExtracted(ctx, db, sys, d.ID); err != nil {
			t.Fatalf("ensure %s: %v", d.Title, err)
		}
	}
	// An old version mentions a word the current version does not.
	old := mkDoc(t, db, files, other, "Versioned", "public", "documents/v1.txt", []byte("Kafue dam tender, first draft"))
	if err := s.EnsureExtracted(ctx, db, sys, old.ID); err != nil {
		t.Fatalf("ensure v1: %v", err)
	}
	files.files[tenant+"/documents/v2.txt"] = []byte("Second draft without the old word")
	if err := db.Model(&models.Document{}).Where("id = ?", old.ID).Updates(map[string]interface{}{"version": 2, "file_path": "documents/v2.txt"}).Error; err != nil {
		t.Fatal(err)
	}
	if err := s.EnsureExtracted(ctx, db, sys, old.ID); err != nil {
		t.Fatalf("ensure v2: %v", err)
	}

	hits, err := s.Search(ctx, db, actorFor(me), "zambezi", 10)
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	got := map[uuid.UUID]SearchHit{}
	for _, h := range hits {
		got[h.DocumentID] = h
	}
	if _, ok := got[hidden.ID]; ok {
		t.Fatal("search returned a document the user may not open")
	}
	if len(got) != 2 || got[public.ID].Title != "Public report" || got[mine.ID].Page != 1 {
		t.Fatalf("hits: %+v", hits)
	}
	if !strings.Contains(got[public.ID].Snippet, "**Zambezi**") || got[public.ID].Rank <= 0 {
		t.Fatalf("snippet or rank: %+v", got[public.ID])
	}
	// Stemming: "contract" matches "contracts".
	if hits, _ := s.Search(ctx, db, actorFor(me), "contract", 10); len(hits) != 1 || hits[0].DocumentID != mine.ID {
		t.Fatalf("stemmed search: %+v", hits)
	}
	if hits, _ := s.Search(ctx, db, actorFor(admin), "zambezi", 10); len(hits) != 3 {
		t.Fatalf("admin sees all three, got %d", len(hits))
	}
	if hits, _ := s.Search(ctx, db, actorFor(admin), "kafue", 10); len(hits) != 0 {
		t.Fatalf("old versions must not be searched, got %+v", hits)
	}
	// The old version's text stays for quote checks.
	id := old.ID
	if txt, ok, _ := s.Text(ctx, db, tenant, proposals.Evidence{Kind: proposals.EvidenceDocument, DocumentID: &id, Version: 1, Page: 1}); !ok || !strings.Contains(txt, "Kafue") {
		t.Fatalf("old version text: %q %v", txt, ok)
	}
	if _, err := s.Search(ctx, db, profiles.Actor{TenantID: tenant}, "zambezi", 10); !errors.Is(err, ErrNoUser) {
		t.Fatalf("search without user: %v", err)
	}
}

func TestAccessDeniedLooksNotFound(t *testing.T) {
	db, files := setup(t)
	other := testdb.User(t, db, tenant, "user")
	me := testdb.User(t, db, tenant, "user")
	hidden := mkDoc(t, db, files, other, "Department memo", "department", "documents/h.pdf", makePDF([]string{"Confidential pricing for the Ndola plant"}))
	fake := llmtest.New()
	s := &Service{Files: files, LLM: fake}
	ctx := context.Background()
	a := actorFor(me)

	if _, err := s.ReadPages(ctx, db, a, hidden.ID, 1, 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("read denied: %v", err)
	}
	if _, err := s.FileID(ctx, db, a, hidden.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("file id denied: %v", err)
	}
	if err := s.EnsureExtracted(ctx, db, a, hidden.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("ensure denied: %v", err)
	}
	if _, err := s.ReadPages(ctx, db, a, uuid.New(), 1, 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	if files.reads != 0 || len(fake.Uploads()) != 0 {
		t.Fatal("a denied read must not touch storage or the Files API")
	}

	// The owner gets the file id, uploaded once and cached.
	o := actorFor(other)
	id1, err := s.FileID(ctx, db, o, hidden.ID)
	if err != nil {
		t.Fatalf("file id: %v", err)
	}
	id2, err := s.FileID(ctx, db, o, hidden.ID)
	if err != nil || id1 != id2 || len(fake.Uploads()) != 1 {
		t.Fatalf("cache: %q %q %v uploads=%d", id1, id2, err, len(fake.Uploads()))
	}
	up := fake.Uploads()[0]
	if up.MIME != "application/pdf" || up.Meta.Feature != FeatureUpload || !up.Meta.Sensitive {
		t.Fatalf("upload: %+v", up.Meta)
	}
}
