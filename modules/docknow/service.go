package docknow

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"backend/internal/llm"
	"backend/models"
	"backend/modules/profiles"
	"backend/modules/proposals"
	"backend/services"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// More errors (the contract's ErrNotFound, ErrNotExtracted, ErrUnsupported
// are in docknow.go).
var (
	ErrNoUser  = errors.New("a user is required to read documents")
	ErrNoModel = errors.New("the model client is not configured")
	ErrNoFiles = errors.New("the document file reader is not configured")
)

// Limits for reads and search.
const (
	MaxReadPages       = 50
	DefaultSearchLimit = 10
	MaxSearchLimit     = 50
)

// headlineOptions controls ts_headline snippets. Matches are wrapped in ** so
// agents and the UI can see them without HTML.
const headlineOptions = `StartSel=**, StopSel=**, MaxWords=35, MinWords=12, MaxFragments=2, FragmentDelimiter=" ... "`

var _ proposals.SourceText = (*Service)(nil)

// clean returns a session without clauses carried over from a request session.
func clean(db *gorm.DB) *gorm.DB { return db.Session(&gorm.Session{NewDB: true}) }

// loadDocument loads a document of the tenant that is not deleted.
func loadDocument(db *gorm.DB, tenantID string, id uuid.UUID) (*models.Document, error) {
	var doc models.Document
	err := clean(db).Where("tenant_id = ? AND id = ? AND status <> ?", tenantID, id, "deleted").First(&doc).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &doc, nil
}

// visibleDocument loads a document the actor may open. A missing document and
// a document the actor may not open both return ErrNotFound.
func visibleDocument(db *gorm.DB, actor profiles.Actor, id uuid.UUID) (*models.Document, error) {
	if actor.User == nil {
		return nil, ErrNoUser
	}
	if actor.User.TenantID != actor.TenantID {
		return nil, ErrNotFound
	}
	doc, err := loadDocument(db, actor.TenantID, id)
	if err != nil {
		return nil, err
	}
	if !services.CanAccessDocument(clean(db), actor.User, doc) {
		return nil, ErrNotFound
	}
	return doc, nil
}

func sha256Hex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// pagesCurrent reports whether stored pages match the document's current
// version (and its FileHash, when the document has one).
func pagesCurrent(db *gorm.DB, doc *models.Document) (bool, error) {
	var row struct {
		N    int64
		Hash string
	}
	err := clean(db).Model(&models.DocumentPage{}).
		Select("count(*) AS n, coalesce(max(file_hash), '') AS hash").
		Where("tenant_id = ? AND document_id = ? AND version = ?", doc.TenantID, doc.ID, doc.Version).
		Scan(&row).Error
	if err != nil {
		return false, err
	}
	return row.N > 0 && (doc.FileHash == "" || row.Hash == doc.FileHash), nil
}

// storedPage is a page about to be saved.
type storedPage struct {
	Text   string
	Method string
}

func asPages(texts []string, method string) []storedPage {
	out := make([]storedPage, len(texts))
	for i, t := range texts {
		out[i] = storedPage{Text: t, Method: method}
	}
	return out
}

// ensure stores per-page text for the document's current version. Whatever can
// be read without the model is read first; scanned pages and images are saved
// as pending. With useModel, pending pages are then read by the model. No
// transaction is held while files are read or the model is called.
func (s *Service) ensure(ctx context.Context, db *gorm.DB, doc *models.Document, userID uuid.UUID, useModel bool) error {
	current, err := pagesCurrent(db, doc)
	if err != nil {
		return err
	}
	var data []byte
	if !current {
		if data, err = s.extract(ctx, db, doc, userID, useModel); err != nil {
			return err
		}
	}
	if !useModel {
		return nil
	}
	return s.resolvePending(ctx, db, doc, data, userID)
}

// extract reads the file and saves its pages. It returns the file bytes when it
// read them. The model is used here only for a PDF the parser cannot read at
// all, and only with useModel; without it nothing is saved for such a file.
func (s *Service) extract(ctx context.Context, db *gorm.DB, doc *models.Document, userID uuid.UUID, useModel bool) ([]byte, error) {
	kind := fileKind(doc.FilePath, doc.FileName, nil)
	if kind == kindOther && filepath.Ext(doc.FilePath) != "" {
		return nil, fmt.Errorf("%w: %s", ErrUnsupported, strings.ToLower(filepath.Ext(doc.FilePath)))
	}

	var err error
	hash := doc.FileHash
	var data []byte
	if kind != kindExtractor || hash == "" {
		if s.Files == nil {
			return nil, ErrNoFiles
		}
		if data, err = s.Files.Read(ctx, doc.TenantID, doc.FilePath); err != nil {
			return nil, err
		}
		kind = fileKind(doc.FilePath, doc.FileName, head(data))
		if hash == "" {
			hash = sha256Hex(data)
		}
	}

	var pages []storedPage
	switch kind {
	case kindPDF:
		read, perr := pdfPages(data)
		if perr != nil || len(read) == 0 {
			if !useModel {
				return data, nil
			}
			src, err := s.pdfSource(ctx, db, doc, data, userID)
			if err != nil {
				return nil, err
			}
			texts, err := s.readNative(ctx, callMeta(doc.TenantID, userID, FeatureExtract), src)
			if err != nil {
				return nil, err
			}
			pages = asPages(texts, MethodNative)
			break
		}
		for _, p := range read {
			method := MethodPDFText
			if p.Scanned {
				method = MethodPending // keeps any thin text layer searchable meanwhile
			}
			pages = append(pages, storedPage{Text: p.Text, Method: method})
		}
	case kindPlain:
		pages = asPages(splitText(cleanText(string(data)), MaxPageRunes), MethodText)
	case kindSlides:
		texts, err := pptxPages(data)
		if err != nil {
			return nil, err
		}
		pages = asPages(texts, MethodSlides)
	case kindImage:
		pages = []storedPage{{Method: MethodPending}}
	case kindExtractor:
		if s.Extractor == nil {
			return nil, fmt.Errorf("%w: no text extractor configured", ErrUnsupported)
		}
		text, err := s.Extractor.ExtractText(doc.TenantID, doc.FilePath)
		if err != nil {
			return nil, fmt.Errorf("docknow: extract text: %w", err)
		}
		pages = asPages(splitText(cleanText(text), MaxPageRunes), MethodText)
	default:
		return nil, ErrUnsupported
	}
	if len(pages) == 0 {
		return nil, fmt.Errorf("%w: no text found in the file", ErrNotExtracted)
	}
	return data, storePages(db, doc, hash, pages)
}

// pdfSource is how a PDF is handed to the model: inline, or through the Files
// API when it is large.
func (s *Service) pdfSource(ctx context.Context, db *gorm.DB, doc *models.Document, data []byte, userID uuid.UUID) (nativeSource, error) {
	if len(data) <= nativeInlineMax {
		return nativeSource{Data: data}, nil
	}
	id, err := s.fileID(ctx, db, doc, data, userID)
	if err != nil {
		return nativeSource{}, err
	}
	return nativeSource{FileID: id}, nil
}

// resolvePending has the model read the pages still marked pending. data may be
// nil; the file is read when needed. Pages the model does not return (and PDF
// pages past MaxPDFPages) stay pending.
func (s *Service) resolvePending(ctx context.Context, db *gorm.DB, doc *models.Document, data []byte, userID uuid.UUID) error {
	var nums []int
	if err := clean(db).Model(&models.DocumentPage{}).
		Where("tenant_id = ? AND document_id = ? AND version = ? AND method = ? AND page <= ?",
			doc.TenantID, doc.ID, doc.Version, MethodPending, MaxPDFPages).
		Order("page").Pluck("page", &nums).Error; err != nil {
		return err
	}
	if len(nums) == 0 {
		return nil
	}
	if err := s.requireModel(); err != nil {
		return err
	}
	if data == nil {
		if s.Files == nil {
			return ErrNoFiles
		}
		var err error
		if data, err = s.Files.Read(ctx, doc.TenantID, doc.FilePath); err != nil {
			return err
		}
	}
	meta := callMeta(doc.TenantID, userID, FeatureExtract)
	got := map[int]string{}
	if fileKind(doc.FilePath, doc.FileName, head(data)) == kindImage {
		texts, err := s.readImage(ctx, meta, data)
		if err != nil {
			return err
		}
		got[1] = texts[0]
	} else {
		src, err := s.pdfSource(ctx, db, doc, data, userID)
		if err != nil {
			return err
		}
		if got, err = s.readNativePages(ctx, meta, src, nums); err != nil {
			return err
		}
	}
	return clean(db).Transaction(func(tx *gorm.DB) error {
		for page, text := range got {
			if err := tx.Model(&models.DocumentPage{}).
				Where("tenant_id = ? AND document_id = ? AND version = ? AND page = ? AND method = ?",
					doc.TenantID, doc.ID, doc.Version, page, MethodPending).
				Updates(map[string]any{"text": text, "method": MethodNative}).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

func head(b []byte) []byte {
	if len(b) > 8 {
		return b[:8]
	}
	return b
}

// pagesLockNamespace keeps the page locks apart from other advisory locks.
const pagesLockNamespace = 7342

// storePages replaces the pages of the document's current version in one short
// transaction. Writers of one document take turns, and a writer that finds
// current pages leaves them, so pages the model already read are not lost.
func storePages(db *gorm.DB, doc *models.Document, hash string, pages []storedPage) error {
	now := time.Now()
	rows := make([]models.DocumentPage, len(pages))
	for i, p := range pages {
		rows[i] = models.DocumentPage{
			ID: uuid.New(), TenantID: doc.TenantID, DocumentID: doc.ID, Version: doc.Version,
			FileHash: hash, Page: i + 1, Text: p.Text, Method: p.Method, CreatedAt: now,
		}
	}
	return clean(db).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(?, hashtext(?))", pagesLockNamespace, doc.ID.String()).Error; err != nil {
			return err
		}
		if current, err := pagesCurrent(tx, doc); err != nil || current {
			return err
		}
		if err := tx.Where("tenant_id = ? AND document_id = ? AND version = ?", doc.TenantID, doc.ID, doc.Version).
			Delete(&models.DocumentPage{}).Error; err != nil {
			return err
		}
		return tx.Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(rows, 100).Error
	})
}

// fileID returns the cached Files API id of the current version, uploading
// the file once. data may be nil; it is read when an upload is needed. No
// access check: callers check first.
func (s *Service) fileID(ctx context.Context, db *gorm.DB, doc *models.Document, data []byte, userID uuid.UUID) (string, error) {
	var row models.DocumentFile
	err := clean(db).Where("tenant_id = ? AND document_id = ? AND version = ?", doc.TenantID, doc.ID, doc.Version).First(&row).Error
	if err == nil && row.FileID != "" && (doc.FileHash == "" || row.FileHash == doc.FileHash) {
		now := time.Now()
		clean(db).Model(&models.DocumentFile{}).Where("id = ?", row.ID).Update("last_checked_at", now)
		return row.FileID, nil
	}
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return "", err
	}
	if s.LLM == nil || !s.LLM.Configured() {
		return "", ErrNoModel
	}
	if data == nil {
		if s.Files == nil {
			return "", ErrNoFiles
		}
		if data, err = s.Files.Read(ctx, doc.TenantID, doc.FilePath); err != nil {
			return "", err
		}
	}
	kind := fileKind(doc.FilePath, doc.FileName, head(data))
	if kind != kindPDF && kind != kindPlain {
		return "", fmt.Errorf("%w: only PDF and plain text files can be sent as documents", ErrUnsupported)
	}
	hash := doc.FileHash
	if hash == "" {
		hash = sha256Hex(data)
	}
	name := doc.FileName
	if name == "" {
		name = filepath.Base(doc.FilePath)
	}
	id, err := s.LLM.UploadFile(ctx, llm.FileUpload{
		Meta: callMeta(doc.TenantID, userID, FeatureUpload), Name: name, MIME: mimeFor(kind), Data: data,
	})
	if err != nil {
		return "", fmt.Errorf("docknow: upload file: %w", err)
	}
	now := time.Now()
	rec := models.DocumentFile{
		ID: uuid.New(), TenantID: doc.TenantID, DocumentID: doc.ID, Version: doc.Version,
		FileHash: hash, FileID: id, UploadedAt: now, LastCheckedAt: &now,
	}
	err = clean(db).Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "document_id"}, {Name: "version"}},
		DoUpdates: clause.AssignmentColumns([]string{"file_hash", "file_id", "uploaded_at", "last_checked_at", "expires_at"}),
	}).Create(&rec).Error
	if err != nil {
		return "", err
	}
	return id, nil
}

// loadPages returns stored pages from..to of one version, in page order.
func loadPages(db *gorm.DB, tenantID string, docID uuid.UUID, version, from, to int) ([]models.DocumentPage, error) {
	var rows []models.DocumentPage
	err := clean(db).Where("tenant_id = ? AND document_id = ? AND version = ? AND page BETWEEN ? AND ?", tenantID, docID, version, from, to).
		Order("page").Find(&rows).Error
	return rows, err
}

func (s *Service) readPages(ctx context.Context, db *gorm.DB, actor profiles.Actor, documentID uuid.UUID, from, to int) ([]Page, error) {
	doc, err := visibleDocument(db, actor, documentID)
	if err != nil {
		return nil, err
	}
	if from < 1 {
		from = 1
	}
	if to < from {
		to = from
	}
	if to-from+1 > MaxReadPages {
		to = from + MaxReadPages - 1
	}
	// A failure to read scanned pages does not block a range of typed pages.
	ensureErr := s.ensure(ctx, db, doc, actor.UserID, true)
	current, err := pagesCurrent(db, doc)
	if err != nil {
		return nil, err
	}
	if !current {
		if ensureErr != nil {
			return nil, ensureErr
		}
		return nil, ErrNotExtracted
	}
	rows, err := loadPages(db, doc.TenantID, doc.ID, doc.Version, from, to)
	if err != nil {
		return nil, err
	}
	if ensureErr != nil && len(rows) == 0 {
		return nil, ensureErr
	}
	out := make([]Page, len(rows))
	for i, r := range rows {
		// Never pass off an unread scanned page as its text.
		if r.Method == MethodPending {
			if ensureErr != nil {
				return nil, ensureErr
			}
			return nil, fmt.Errorf("%w: page %d has not been read yet", ErrNotExtracted, r.Page)
		}
		out[i] = Page{DocumentID: r.DocumentID, Version: r.Version, Page: r.Page, Text: r.Text}
	}
	return out, nil
}

func (s *Service) search(ctx context.Context, db *gorm.DB, actor profiles.Actor, query string, limit int) ([]SearchHit, error) {
	if actor.User == nil {
		return nil, ErrNoUser
	}
	query = strings.TrimSpace(query)
	if query == "" || actor.User.TenantID != actor.TenantID {
		return []SearchHit{}, nil
	}
	if limit <= 0 {
		limit = DefaultSearchLimit
	}
	if limit > MaxSearchLimit {
		limit = MaxSearchLimit
	}
	// The visibility filter gets a session of its own: it runs role lookups on
	// the session it is given, and its OR clauses stay grouped in a subquery.
	visible := services.ApplyDocumentVisibilityFilter(clean(db), actor.User).
		Model(&models.Document{}).Select("documents.id").
		Where("documents.tenant_id = ?", actor.TenantID)

	sql := `SELECT h.document_id, h.title, h.version, h.page, h.rank,
		ts_headline('` + SearchConfig + `'::regconfig, h.text, h.q, ?) AS snippet
	FROM (
		SELECT p.document_id, d.title, p.version, p.page, p.text, q.q, ts_rank_cd(p.search, q.q) AS rank
		FROM document_pages p
		JOIN documents d ON d.id = p.document_id AND d.tenant_id = p.tenant_id AND d.version = p.version
		CROSS JOIN websearch_to_tsquery('` + SearchConfig + `'::regconfig, ?) AS q(q)
		WHERE p.tenant_id = ? AND d.deleted_at IS NULL AND d.status <> 'deleted'
			AND p.search @@ q.q AND p.document_id IN (?)
		ORDER BY rank DESC, p.document_id, p.page
		LIMIT ?
	) h
	ORDER BY h.rank DESC, h.title, h.page`

	hits := []SearchHit{}
	if err := clean(db).WithContext(ctx).Raw(sql, headlineOptions, query, actor.TenantID, visible, limit).Scan(&hits).Error; err != nil {
		return nil, fmt.Errorf("docknow: search: %w", err)
	}
	return hits, nil
}

func (s *Service) text(db *gorm.DB, tenantID string, ev proposals.Evidence) (string, bool, error) {
	if ev.Kind != proposals.EvidenceDocument || ev.DocumentID == nil {
		return "", false, nil
	}
	version := ev.Version
	if version <= 0 {
		doc, err := loadDocument(db, tenantID, *ev.DocumentID)
		if errors.Is(err, ErrNotFound) {
			return "", false, nil
		}
		if err != nil {
			return "", false, err
		}
		version = doc.Version
	}
	if ev.Page > 0 {
		rows, err := loadPages(db, tenantID, *ev.DocumentID, version, ev.Page, ev.Page)
		if err != nil {
			return "", false, err
		}
		if len(rows) == 1 {
			// an unread scanned page cannot confirm or refute a quote
			if rows[0].Method == MethodPending {
				return "", false, nil
			}
			return rows[0].Text, true, nil
		}
		// The version has text but not this page: the cited page does not exist,
		// so the quote cannot be in it.
		var n int64
		if err := clean(db).Model(&models.DocumentPage{}).
			Where("tenant_id = ? AND document_id = ? AND version = ?", tenantID, *ev.DocumentID, version).
			Count(&n).Error; err != nil {
			return "", false, err
		}
		return "", n > 0, nil
	}
	rows, err := loadPages(db, tenantID, *ev.DocumentID, version, 1, 1<<30)
	if err != nil || len(rows) == 0 {
		return "", false, err
	}
	parts := make([]string, len(rows))
	for i, r := range rows {
		if r.Method == MethodPending {
			return "", false, nil
		}
		parts[i] = r.Text
	}
	return strings.Join(parts, "\n\n"), true, nil
}
