// Package docknow is the document knowledge layer: stored text per document
// version and page, Files API ids, full-text search, and access-checked reads
// for agents and AI features.
//
// Every read is checked with services.CanAccessDocument or
// services.ApplyDocumentVisibilityFilter for the acting user. Callers never
// receive a document the user could not open themselves.
//
// Ownership (Wave 2): docknow.go is the contract and changes only through the
// lead. Everything else in this package belongs to Q4.
package docknow

import (
	"context"
	"errors"

	"backend/internal/llm"
	"backend/models"
	"backend/modules/profiles"
	"backend/modules/proposals"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Page is the text of one page of one document version.
type Page struct {
	DocumentID uuid.UUID `json:"document_id"`
	Version    int       `json:"version"`
	Page       int       `json:"page"`
	Text       string    `json:"text"`
}

// SearchHit is one full-text search result.
type SearchHit struct {
	DocumentID uuid.UUID `json:"document_id"`
	Title      string    `json:"title"`
	Version    int       `json:"version"`
	Page       int       `json:"page"`
	Snippet    string    `json:"snippet"`
	Rank       float64   `json:"rank"`
}

// Errors.
var (
	ErrNotFound       = errors.New("document not found")
	ErrNotExtracted   = errors.New("document text is not available yet")
	ErrUnsupported    = errors.New("document type is not supported")
	errNotImplemented = errors.New("not implemented")
)

// TextExtractor reads plain text from stored files (services.ExtractionService).
type TextExtractor interface {
	ExtractText(tenantID, filePath string) (string, error)
}

// FileReader returns the stored bytes of a document version.
type FileReader interface {
	Read(ctx context.Context, tenantID, filePath string) ([]byte, error)
}

// Service is the document knowledge layer. Method bodies belong to Q4.
type Service struct {
	LLM       llm.Client // native PDF reading for scanned files, Files API uploads
	Models    llm.ModelResolver
	Extractor TextExtractor
	Files     FileReader
}

// EnsureExtracted stores per-page text for the document's current version if
// it is missing or the file hash changed. Safe to call repeatedly.
//
// An actor with a nil User is a system caller (a background job after an
// upload): only the tenant is checked, since nothing is returned. With a User,
// the actor must be able to open the document. Unsupported file types return
// an error wrapping ErrUnsupported; callers after an upload may ignore it.
func (s *Service) EnsureExtracted(ctx context.Context, db *gorm.DB, actor profiles.Actor, documentID uuid.UUID) error {
	var doc *models.Document
	var err error
	if actor.User == nil {
		doc, err = loadDocument(db, actor.TenantID, documentID)
	} else {
		doc, err = visibleDocument(db, actor, documentID)
	}
	if err != nil {
		return err
	}
	return s.ensure(ctx, db, doc, actor.UserID, true)
}

// Search runs full-text search over documents the actor may open. Only the
// current version of each document is searched. Snippets mark matches with **.
func (s *Service) Search(ctx context.Context, db *gorm.DB, actor profiles.Actor, query string, limit int) ([]SearchHit, error) {
	return s.search(ctx, db, actor, query, limit)
}

// ReadPages returns pages from..to (inclusive, 1-based) of the current version.
// At most MaxReadPages are returned. Text is extracted first if missing.
func (s *Service) ReadPages(ctx context.Context, db *gorm.DB, actor profiles.Actor, documentID uuid.UUID, from, to int) ([]Page, error) {
	return s.readPages(ctx, db, actor, documentID, from, to)
}

// FileID returns the Files API id for the current version, uploading it once.
func (s *Service) FileID(ctx context.Context, db *gorm.DB, actor profiles.Actor, documentID uuid.UUID) (string, error) {
	doc, err := visibleDocument(db, actor, documentID)
	if err != nil {
		return "", err
	}
	return s.fileID(ctx, db, doc, nil, actor.UserID)
}

// Text implements proposals.SourceText for DOCUMENT evidence (no access check:
// used by validation inside the tenant, never returned to a user).
//
// Page 0 returns the whole version. Version 0 means the current version. The
// bool is false when no text is stored for that version (or the evidence is
// not DOCUMENT); it is true with empty text when the version has text but not
// the cited page.
func (s *Service) Text(ctx context.Context, db *gorm.DB, tenantID string, ev proposals.Evidence) (string, bool, error) {
	return s.text(db.WithContext(ctx), tenantID, ev)
}
