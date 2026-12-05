package contracts

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"backend/external/clients"
	"backend/models"
	"backend/modules/profiles"
	"backend/services"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Permission codes.
const (
	PermView   = "contracts.view"
	PermManage = "contracts.manage"
)

// Errors the handler maps to HTTP answers.
var (
	ErrNotFound  = errors.New("not found")
	ErrInvalid   = errors.New("invalid")
	ErrConflict  = errors.New("conflict")
	ErrForbidden = errors.New("forbidden")
)

func invalid(format string, args ...interface{}) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

func conflict(format string, args ...interface{}) error {
	return fmt.Errorf("%w: %s", ErrConflict, fmt.Sprintf(format, args...))
}

// UserMessage is the text after the error kind, for showing to the user.
func UserMessage(err error) string {
	msg := err.Error()
	for _, p := range []string{ErrInvalid.Error() + ": ", ErrConflict.Error() + ": "} {
		if i := strings.Index(msg, p); i >= 0 {
			return msg[i+len(p):]
		}
	}
	return msg
}

// AI is what ContractIQ needs from the model provider. Production wires
// NewClaudeAI on the shared Claude client: no second AI integration.
type AI interface {
	clients.TextCompleter
	clients.MediaGenerator
}

// Files reads a stored document file. Production wraps the existing upload service.
type Files interface {
	Read(tenantID, path string) ([]byte, error)
}

// Mailer sends email. Production passes the existing email service.
type Mailer interface {
	SendEmail(to, subject, body string) error
}

// Service holds ContractIQ's dependencies. AI, Files and Mail may be nil: a
// contract is then saved and its terms are entered by hand.
type Service struct {
	AI          AI
	Files       Files
	Mail        Mailer
	Now         func() time.Time
	FrontendURL string
	Timeout     time.Duration
	// Background runs reading work after the request returns; tests run it inline.
	Background func(func())
	// Deals links contracts to deals; nil when deals are not set up, and then
	// contracts cannot be linked to a deal.
	Deals Deals
}

// Deals is what ContractIQ needs from the deals module (deals.Access in main).
type Deals interface {
	// Lookup returns what actor may know about the deal; found is false when the
	// tenant has no such deal.
	Lookup(db *gorm.DB, actor profiles.Actor, id uuid.UUID) (d models.DealAccess, found bool)
}

// NewService returns a service with production defaults.
func NewService(ai AI, files Files, mail Mailer, frontendURL string) *Service {
	return &Service{
		AI: ai, Files: files, Mail: mail, FrontendURL: strings.TrimRight(frontendURL, "/"),
		Now:        func() time.Time { return time.Now().UTC() },
		Timeout:    4 * time.Minute,
		Background: func(f func()) { go f() },
	}
}

func clean(db *gorm.DB) *gorm.DB { return db.Session(&gorm.Session{NewDB: true}) }

// audit writes an audit row that names fields and ids but never values.
func audit(tx *gorm.DB, actor profiles.Actor, action string, id uuid.UUID, details map[string]interface{}) error {
	b, _ := json.Marshal(details)
	row := models.AuditLog{
		TenantBaseModel: models.TenantBaseModel{TenantID: actor.TenantID},
		UserID:          actor.UserID, Action: action, Resource: "contracts", ResourceID: id.String(), Details: string(b),
	}
	if actor.UserID == uuid.Nil {
		return clean(tx).Omit("UserID").Create(&row).Error // a system action
	}
	return clean(tx).Create(&row).Error
}

// ---- loading and access ----

func (s *Service) loadContract(db *gorm.DB, tenantID string, id uuid.UUID) (*models.Contract, error) {
	var c models.Contract
	if err := clean(db).Where("tenant_id = ? AND id = ?", tenantID, id).First(&c).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &c, nil
}

func loadDocument(db *gorm.DB, tenantID string, id uuid.UUID) (*models.Document, error) {
	var d models.Document
	if err := clean(db).Where("tenant_id = ? AND id = ?", tenantID, id).First(&d).Error; err != nil {
		return nil, ErrNotFound
	}
	return &d, nil
}

// canOpen applies the document's own access rules: a contract is a document.
func canOpen(db *gorm.DB, actor profiles.Actor, doc *models.Document) bool {
	return actor.User != nil && services.CanAccessDocument(clean(db), actor.User, doc)
}

// Open loads a contract the actor may open, with its document.
func (s *Service) Open(db *gorm.DB, actor profiles.Actor, id uuid.UUID) (*models.Contract, *models.Document, error) {
	c, err := s.loadContract(db, actor.TenantID, id)
	if err != nil {
		return nil, nil, err
	}
	doc, err := loadDocument(db, actor.TenantID, c.DocumentID)
	if err != nil || !canOpen(db, actor, doc) {
		return nil, nil, ErrNotFound // a contract the actor may not open does not exist for them
	}
	return c, doc, nil
}

func loadTerms(db *gorm.DB, tenantID string, contractID uuid.UUID) ([]models.ContractTerm, error) {
	var terms []models.ContractTerm
	err := clean(db).Where("tenant_id = ? AND contract_id = ?", tenantID, contractID).Order("created_at ASC").Find(&terms).Error
	return terms, err
}

// ---- create ----

// CreateInput puts a contract layer on a document that was uploaded through the
// existing document flow.
type CreateInput struct {
	DocumentID uuid.UUID
	AccountID  uuid.UUID
	SignerIDs  []uuid.UUID
	DealID     string
	DealRef    *uuid.UUID // the linked deal, chosen with the deal picker
	Title      string
}

func cleanDealID(s string) (string, error) {
	s = strings.TrimSpace(s)
	if len(s) > 64 {
		return "", invalid("the deal id is too long")
	}
	for _, r := range s {
		if !(unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("-_./#", r)) {
			return "", invalid("the deal id may only contain letters, digits and - _ . / #")
		}
	}
	return s, nil
}

func checkSigners(tx *gorm.DB, tenantID string, ids []uuid.UUID) ([]uuid.UUID, error) {
	seen := map[uuid.UUID]bool{}
	var out []uuid.UUID
	for _, id := range ids {
		if id == uuid.Nil || seen[id] {
			continue
		}
		seen[id] = true
		var n int64
		clean(tx).Model(&models.Contact{}).Where("tenant_id = ? AND id = ? AND merged_into_id IS NULL", tenantID, id).Count(&n)
		if n == 0 {
			return nil, invalid("a signer was not found among your people")
		}
		out = append(out, id)
	}
	if len(out) > 20 {
		return nil, invalid("at most 20 signers")
	}
	return out, nil
}

// Create adds the contract layer and starts reading the file in the background.
func (s *Service) Create(db *gorm.DB, actor profiles.Actor, in CreateInput) (*models.Contract, error) {
	if actor.User == nil {
		return nil, ErrForbidden
	}
	doc, err := loadDocument(db, actor.TenantID, in.DocumentID)
	if err != nil || !canOpen(db, actor, doc) {
		return nil, invalid("the document was not found")
	}
	dealID, err := cleanDealID(in.DealID)
	if err != nil {
		return nil, err
	}
	title := strings.Join(strings.Fields(in.Title), " ")
	if title == "" {
		title = doc.Title
	}
	if title == "" {
		title = doc.FileName
	}
	if len([]rune(title)) > 200 {
		title = string([]rune(title)[:200])
	}
	var c models.Contract
	err = clean(db).Transaction(func(tx *gorm.DB) error {
		var acc models.Account
		if err := clean(tx).Where("tenant_id = ? AND id = ? AND merged_into_id IS NULL", actor.TenantID, in.AccountID).First(&acc).Error; err != nil {
			return invalid("choose the company the contract is with")
		}
		// one contract per document
		var n int64
		clean(tx).Model(&models.Contract{}).Where("tenant_id = ? AND document_id = ?", actor.TenantID, doc.ID).Count(&n)
		if n > 0 {
			return conflict("this document is already a contract")
		}
		signers, err := checkSigners(tx, actor.TenantID, in.SignerIDs)
		if err != nil {
			return err
		}
		if in.DealRef != nil {
			ref, err := s.checkDeal(tx, actor, *in.DealRef, acc.ID)
			if err != nil {
				return err
			}
			dealID = ref
		}
		now := s.Now()
		c = models.Contract{
			TenantBaseModel: models.TenantBaseModel{TenantID: actor.TenantID},
			DocumentID:      doc.ID, AccountID: acc.ID, DealID: dealID, DealRef: in.DealRef, Title: title, CreatedBy: actor.UserID,
			Stage: StageQueued, StageStartedAt: &now, DocumentVersion: doc.Version,
		}
		if s.AI == nil || s.Files == nil {
			c.Stage, c.StageError, c.ReadMethod, c.ReadFinishedAt = StageFailed, "AI_UNAVAILABLE", ReadManual, &now
		}
		if err := clean(tx).Create(&c).Error; err != nil {
			if isUniqueViolation(err) {
				return conflict("this document is already a contract")
			}
			return err
		}
		for _, sid := range signers {
			if err := clean(tx).Create(&models.ContractSigner{TenantBaseModel: models.TenantBaseModel{TenantID: actor.TenantID}, ContractID: c.ID, ContactID: sid}).Error; err != nil {
				return err
			}
		}
		return nil // the request is audited by the audit middleware (see handler.go)
	})
	if err != nil {
		return nil, err
	}
	// the document also appears in the company's Documents tab
	if err := profiles.LinkDocument(db, actor, c.AccountID, c.DocumentID); err != nil {
		log.Printf("contractiq: linking document to company: %v", err)
	}
	if c.Stage == StageQueued {
		s.start(db, c.TenantID, c.ID)
	}
	return &c, nil
}

// Update changes the title, deal id and signers.
type UpdateInput struct {
	Title     *string
	DealID    *string
	SignerIDs *[]uuid.UUID
	// DealRefSet with DealRef links the contract to a deal; with nil it unlinks it
	DealRefSet bool
	DealRef    *uuid.UUID
}

// It returns the names of the fields that changed, for the audit row.
func (s *Service) Update(db *gorm.DB, actor profiles.Actor, id uuid.UUID, in UpdateInput) ([]string, error) {
	c, _, err := s.Open(db, actor, id)
	if err != nil {
		return nil, err
	}
	changed := []string{}
	err = clean(db).Transaction(func(tx *gorm.DB) error {
		upd := map[string]interface{}{}
		if in.Title != nil {
			t := strings.Join(strings.Fields(*in.Title), " ")
			if t == "" {
				return invalid("a title is required")
			}
			if len([]rune(t)) > 200 {
				t = string([]rune(t)[:200])
			}
			upd["title"], changed = t, append(changed, "title")
		}
		if in.DealID != nil {
			d, err := cleanDealID(*in.DealID)
			if err != nil {
				return err
			}
			upd["deal_id"], changed = d, append(changed, "deal_id")
		}
		if in.DealRefSet {
			upd["deal_ref"], changed = in.DealRef, append(changed, "deal_ref")
			if in.DealRef != nil {
				ref, err := s.checkDeal(tx, actor, *in.DealRef, c.AccountID)
				if err != nil {
					return err
				}
				upd["deal_id"] = ref // the typed id follows the picked deal
			} else if c.DealID != "" {
				// a typed id left in place would match the deal again and be
				// relinked on the next start, so unlinking clears it too
				upd["deal_id"], changed = "", append(changed, "deal_id")
			}
		}
		if len(upd) > 0 {
			if err := clean(tx).Model(&models.Contract{}).Where("tenant_id = ? AND id = ?", c.TenantID, c.ID).Updates(upd).Error; err != nil {
				return err
			}
		}
		if in.SignerIDs != nil {
			signers, err := checkSigners(tx, c.TenantID, *in.SignerIDs)
			if err != nil {
				return err
			}
			if err := clean(tx).Where("tenant_id = ? AND contract_id = ?", c.TenantID, c.ID).Delete(&models.ContractSigner{}).Error; err != nil {
				return err
			}
			for _, sid := range signers {
				if err := clean(tx).Create(&models.ContractSigner{TenantBaseModel: models.TenantBaseModel{TenantID: c.TenantID}, ContractID: c.ID, ContactID: sid}).Error; err != nil {
					return err
				}
			}
			changed = append(changed, "signers")
		}
		return nil
	})
	return changed, err
}

// Reread reads the file again, for example after a new version was uploaded.
// Terms a person reviewed are kept; unreviewed AI terms are replaced.
func (s *Service) Reread(db *gorm.DB, actor profiles.Actor, id uuid.UUID) error {
	c, _, err := s.Open(db, actor, id)
	if err != nil {
		return err
	}
	if s.AI == nil || s.Files == nil {
		return conflict("reading files is not available right now. Enter the terms by hand.")
	}
	res := clean(db).Model(&models.Contract{}).
		Where("tenant_id = ? AND id = ? AND stage IN ?", c.TenantID, c.ID, []string{StageDone, StageFailed}).
		Updates(map[string]interface{}{"stage": StageQueued, "stage_error": "", "attempts": 0, "stage_started_at": s.Now()})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return conflict("the file is being read already")
	}
	s.start(db, c.TenantID, c.ID)
	return nil
}

func isUniqueViolation(err error) bool {
	m := err.Error()
	return strings.Contains(m, "23505") || strings.Contains(m, "duplicate key")
}

// splitText cuts text into parts of at most n characters, at paragraph breaks where possible.
func splitText(text string, n int) []string {
	var parts []string
	for len(text) > n {
		cut := strings.LastIndex(text[:n], "\n\n")
		if cut < n/2 {
			cut = strings.LastIndex(text[:n], "\n")
		}
		if cut < n/2 {
			cut = n
		}
		parts = append(parts, text[:cut])
		text = text[cut:]
	}
	return append(parts, text)
}

// ---- reading ----

func (s *Service) start(db *gorm.DB, tenantID string, id uuid.UUID) {
	base := clean(db)
	s.Background(func() { s.Process(base, tenantID, id) })
}

func (s *Service) setStage(db *gorm.DB, id uuid.UUID, stage string) {
	now := s.Now()
	clean(db).Model(&models.Contract{}).Where("id = ?", id).Updates(map[string]interface{}{"stage": stage, "stage_started_at": now})
}

func (s *Service) fail(db *gorm.DB, id uuid.UUID, reason string) {
	now := s.Now()
	clean(db).Model(&models.Contract{}).Where("id = ?", id).
		Updates(map[string]interface{}{"stage": StageFailed, "stage_error": reason, "read_finished_at": now})
}

// visibleChars counts letters and digits.
func visibleChars(pages []string) int {
	n := 0
	for _, p := range pages {
		for _, r := range p {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				n++
			}
		}
	}
	return n
}

// looksScanned reports whether a PDF has too little text to be read as text.
func looksScanned(pages []string) bool {
	if len(pages) == 0 {
		return true
	}
	n := visibleChars(pages)
	return n < 200 || n/len(pages) < 40
}

const maxScanBytes = 15 << 20

// Process reads one queued contract: text (or the scan), terms, checks, dates.
// It never deletes the contract: on any failure the contract stays, with its
// document, and its terms can be entered by hand.
func (s *Service) Process(db *gorm.DB, tenantID string, id uuid.UUID) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("contractiq: reading %s panicked: %v", id, r)
			s.fail(db, id, "INTERNAL")
		}
	}()
	now := s.Now()
	res := clean(db).Model(&models.Contract{}).Where("tenant_id = ? AND id = ? AND stage = ?", tenantID, id, StageQueued).
		Updates(map[string]interface{}{"stage": StageReading, "stage_started_at": now, "attempts": gorm.Expr("attempts + 1"), "stage_error": ""})
	if res.Error != nil || res.RowsAffected == 0 {
		return
	}
	c, err := s.loadContract(db, tenantID, id)
	if err != nil {
		return
	}
	if s.AI == nil || s.Files == nil {
		s.fail(db, id, "AI_UNAVAILABLE")
		return
	}
	doc, err := loadDocument(db, tenantID, c.DocumentID)
	if err != nil {
		s.fail(db, id, "DOCUMENT_MISSING")
		return
	}
	data, err := s.Files.Read(tenantID, doc.FilePath)
	if err != nil {
		s.fail(db, id, "FILE_UNAVAILABLE")
		return
	}
	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])

	ctx, cancel := context.WithTimeout(withTenant(context.Background(), tenantID), s.Timeout)
	defer cancel()

	ext := strings.ToLower(filepath.Ext(doc.FileName))
	if ext == "" {
		ext = strings.ToLower(filepath.Ext(doc.FilePath))
	}
	mime := http.DetectContentType(data)
	isImage := strings.HasPrefix(mime, "image/jpeg") || strings.HasPrefix(mime, "image/png") || strings.HasPrefix(mime, "image/webp")
	var pages []string
	method := ReadText
	paged := ext == ".pdf" || isImage
	if !isImage {
		pages, err = services.ExtractPages(data, ext)
		if err != nil && ext != ".pdf" {
			s.fail(db, id, "FILE_TYPE")
			return
		}
	}
	if isImage || (ext == ".pdf" && looksScanned(pages)) {
		if len(data) > maxScanBytes {
			s.fail(db, id, "SCAN_TOO_LARGE")
			return
		}
		s.setStage(db, id, StageReadingScan)
		m := "application/pdf"
		if isImage {
			m = strings.Split(mime, ";")[0]
		}
		raw, err := s.AI.GenerateFromMedia(ctx, clients.MediaRequest{MIME: m, Data: data, Prompt: transcribePrompt()})
		if err != nil {
			s.fail(db, id, "SCAN_FAILED")
			return
		}
		pages, err = parseTranscript(raw)
		if err != nil {
			s.fail(db, id, "SCAN_FAILED")
			return
		}
		method = ReadScan
	}
	if visibleChars(pages) < 50 {
		s.fail(db, id, "NO_TEXT")
		return
	}

	s.setStage(db, id, StageExtracting)
	parts, firsts := chunkPages(pages)
	if !paged {
		// a file without pages is split into parts of about chunkChars; quotes are checked against the whole text
		parts, firsts = nil, nil
		for _, part := range splitText(strings.Join(pages, "\n"), chunkChars) {
			parts, firsts = append(parts, []string{part}), append(firsts, 0)
		}
	}
	var cands []Candidate
	for i, part := range parts {
		prompt := extractionPrompt(c.Title, part, firsts[i], paged)
		var got []Candidate
		var lastErr error
		for attempt := 0; attempt < 2; attempt++ {
			raw, err := s.AI.Complete(ctx, prompt)
			if err != nil {
				lastErr = err
				continue
			}
			got, lastErr = ParseTerms(raw, pages, paged)
			if lastErr == nil {
				break
			}
		}
		if lastErr != nil {
			s.fail(db, id, "AI_FAILED")
			return
		}
		cands = append(cands, got...)
	}

	s.setStage(db, id, StageChecking)
	cands = merge(cands)
	pageCount := len(pages)
	if !paged {
		pageCount = 0
	}
	err = clean(db).Transaction(func(tx *gorm.DB) error {
		var cur models.Contract
		if err := clean(tx).Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).First(&cur).Error; err != nil {
			return err
		}
		existing, err := loadTerms(tx, tenantID, id)
		if err != nil {
			return err
		}
		// unreviewed AI terms from an earlier read are replaced
		if err := clean(tx).Where("tenant_id = ? AND contract_id = ? AND source = ? AND review = ?", tenantID, id, SourceAI, ReviewPending).
			Delete(&models.ContractTerm{}).Error; err != nil {
			return err
		}
		reviewed := map[string][]string{}
		for _, t := range existing {
			if v, confirmed, counts := Effective(t); confirmed && counts {
				reviewed[t.Key] = append(reviewed[t.Key], v)
			}
		}
		for _, cand := range cands {
			spec, _ := Spec(cand.Key)
			if prev := reviewed[cand.Key]; len(prev) > 0 {
				same := false
				for _, v := range prev {
					if squash(v) == squash(cand.Value) {
						same = true
					}
				}
				if same || spec.Multi {
					continue // already confirmed by a person
				}
				flag(&cand, "This differs from the value already confirmed. Check which applies.")
			}
			row := models.ContractTerm{
				TenantBaseModel: models.TenantBaseModel{TenantID: tenantID},
				ContractID:      id, Key: cand.Key, Source: SourceAI, AIValue: cand.Value, Quote: cand.Quote, Page: cand.Page,
				Clause: cand.Clause, Confidence: cand.Confidence, Uncertain: cand.Uncertain, UncertainReason: cand.UncertainReason,
				QuoteFound: cand.QuoteFound, Review: ReviewPending,
			}
			if err := clean(tx).Create(&row).Error; err != nil {
				return err
			}
		}
		finished := s.Now()
		if err := clean(tx).Model(&models.Contract{}).Where("id = ?", id).Updates(map[string]interface{}{
			"stage": StageDone, "stage_error": "", "read_method": method, "page_count": pageCount, "file_hash": hash,
			"document_version": doc.Version, "read_finished_at": finished,
		}).Error; err != nil {
			return err
		}
		if err := s.recompute(tx, tenantID, id); err != nil {
			return err
		}
		return s.syncSignals(tx, tenantID, id) // a new end date moves current_until
	})
	if err != nil {
		log.Printf("contractiq: saving terms for %s: %v", id, err)
		s.fail(db, id, "SAVE_FAILED")
		return
	}
	_ = audit(db, profiles.Actor{TenantID: tenantID}, "CONTRACT_READ", id, map[string]interface{}{"method": method, "terms": len(cands), "pages": pageCount})
}

// RequeueStale puts contracts whose reading stopped (a restart, a crash) back in
// the queue, up to three attempts, and fails the rest so they can be entered by hand.
func (s *Service) RequeueStale(db *gorm.DB) int {
	cutoff := s.Now().Add(-s.Timeout - 2*time.Minute)
	// a queued contract whose reading never started (a restart) is picked up again too
	active := []string{StageQueued, StageReading, StageReadingScan, StageExtracting, StageChecking}
	var stuck []models.Contract
	clean(db).Where("stage IN ? AND stage_started_at < ?", active, cutoff).Limit(50).Find(&stuck)
	n := 0
	for _, c := range stuck {
		if c.Attempts >= 3 {
			s.fail(db, c.ID, "TIMEOUT")
			continue
		}
		res := clean(db).Model(&models.Contract{}).Where("id = ? AND stage IN ? AND stage_started_at < ?", c.ID, active, cutoff).
			Updates(map[string]interface{}{"stage": StageQueued})
		if res.RowsAffected == 1 {
			s.start(db, c.TenantID, c.ID)
			n++
		}
	}
	return n
}

// ---- review ----

func (s *Service) loadTerm(tx *gorm.DB, c *models.Contract, termID uuid.UUID) (*models.ContractTerm, error) {
	var t models.ContractTerm
	if err := clean(tx).Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND contract_id = ? AND id = ?", c.TenantID, c.ID, termID).First(&t).Error; err != nil {
		return nil, ErrNotFound
	}
	return &t, nil
}

func (s *Service) reviewWrite(db *gorm.DB, actor profiles.Actor, contractID uuid.UUID, fn func(tx *gorm.DB, c *models.Contract) (string, uuid.UUID, error)) error {
	c, _, err := s.Open(db, actor, contractID)
	if err != nil {
		return err
	}
	return clean(db).Transaction(func(tx *gorm.DB) error {
		// the row lock orders this write after a reading that is saving its terms, so dates are computed from current terms
		var locked models.Contract
		if err := clean(tx).Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND id = ?", c.TenantID, c.ID).First(&locked).Error; err != nil {
			return err
		}
		action, termID, err := fn(tx, c)
		if err != nil {
			return err
		}
		if err := s.recompute(tx, c.TenantID, c.ID); err != nil {
			return err
		}
		if err := s.syncSignals(tx, c.TenantID, c.ID); err != nil {
			return err
		}
		_, _ = action, termID // the request is audited by the audit middleware (see handler.go)
		return nil
	})
}

// ConfirmTerm accepts the AI value of a term as read.
func (s *Service) ConfirmTerm(db *gorm.DB, actor profiles.Actor, contractID, termID uuid.UUID) error {
	return s.reviewWrite(db, actor, contractID, func(tx *gorm.DB, c *models.Contract) (string, uuid.UUID, error) {
		t, err := s.loadTerm(tx, c, termID)
		if err != nil {
			return "", termID, err
		}
		if t.Source == SourceAI && t.AIValue == "" {
			return "", termID, invalid("this value could not be read: enter it instead")
		}
		now := s.Now()
		u := actor.UserID
		return "CONTRACT_TERM_CONFIRM", termID, clean(tx).Model(t).Updates(map[string]interface{}{"review": ReviewConfirmed, "reviewed_by": &u, "reviewed_at": now}).Error
	})
}

// EditTerm sets the value a person read from the contract.
func (s *Service) EditTerm(db *gorm.DB, actor profiles.Actor, contractID, termID uuid.UUID, value string) error {
	return s.reviewWrite(db, actor, contractID, func(tx *gorm.DB, c *models.Contract) (string, uuid.UUID, error) {
		t, err := s.loadTerm(tx, c, termID)
		if err != nil {
			return "", termID, err
		}
		spec, _ := Spec(t.Key)
		v, err := NormalizeValue(spec, value)
		if err != nil {
			return "", termID, invalid("%s", err.Error())
		}
		now := s.Now()
		u := actor.UserID
		review := ReviewEdited
		if t.Source == SourceUser {
			review = ReviewConfirmed
		}
		return "CONTRACT_TERM_EDIT", termID, clean(tx).Model(t).Updates(map[string]interface{}{"review": review, "user_value": v, "reviewed_by": &u, "reviewed_at": now}).Error
	})
}

// RejectTerm marks a term as wrong or not in the contract; it then never counts.
func (s *Service) RejectTerm(db *gorm.DB, actor profiles.Actor, contractID, termID uuid.UUID) error {
	return s.reviewWrite(db, actor, contractID, func(tx *gorm.DB, c *models.Contract) (string, uuid.UUID, error) {
		t, err := s.loadTerm(tx, c, termID)
		if err != nil {
			return "", termID, err
		}
		now := s.Now()
		u := actor.UserID
		return "CONTRACT_TERM_REJECT", termID, clean(tx).Model(t).Updates(map[string]interface{}{"review": ReviewRejected, "reviewed_by": &u, "reviewed_at": now}).Error
	})
}

// AddTermInput is a term typed by a person, when the AI missed it or failed.
type AddTermInput struct {
	Key    string
	Value  string
	Quote  string
	Page   int
	Clause string
}

// AddTerm records a term typed by a person. It counts as confirmed.
func (s *Service) AddTerm(db *gorm.DB, actor profiles.Actor, contractID uuid.UUID, in AddTermInput) (uuid.UUID, error) {
	spec, ok := Spec(strings.TrimSpace(in.Key))
	if !ok {
		return uuid.Nil, invalid("unknown term")
	}
	v, err := NormalizeValue(spec, in.Value)
	if err != nil {
		return uuid.Nil, invalid("%s", err.Error())
	}
	if in.Page < 0 || in.Page > 10000 {
		return uuid.Nil, invalid("the page number is not valid")
	}
	var id uuid.UUID
	err = s.reviewWrite(db, actor, contractID, func(tx *gorm.DB, c *models.Contract) (string, uuid.UUID, error) {
		if !spec.Multi {
			// a single term typed again replaces the earlier typed value
			if err := clean(tx).Model(&models.ContractTerm{}).
				Where("tenant_id = ? AND contract_id = ? AND key = ? AND source = ? AND review <> ?", c.TenantID, c.ID, spec.Key, SourceUser, ReviewRejected).
				Updates(map[string]interface{}{"review": ReviewRejected}).Error; err != nil {
				return "", uuid.Nil, err
			}
		}
		now := s.Now()
		u := actor.UserID
		row := models.ContractTerm{
			TenantBaseModel: models.TenantBaseModel{TenantID: c.TenantID},
			ContractID:      c.ID, Key: spec.Key, Source: SourceUser, UserValue: v, Quote: clip(in.Quote, maxQuoteRunes),
			Page: in.Page, Clause: clip(in.Clause, maxClauseRunes), Confidence: 1, Review: ReviewConfirmed, ReviewedBy: &u, ReviewedAt: &now,
		}
		if err := clean(tx).Create(&row).Error; err != nil {
			return "", uuid.Nil, err
		}
		id = row.ID
		return "CONTRACT_TERM_ADD", row.ID, nil
	})
	return id, err
}

// ---- key dates ----

// recompute stores the key dates that follow from the terms as of today.
func (s *Service) recompute(tx *gorm.DB, tenantID string, id uuid.UUID) error {
	terms, err := loadTerms(tx, tenantID, id)
	if err != nil {
		return err
	}
	k := ComputeDates(terms, s.Now())
	return clean(tx).Model(&models.Contract{}).Where("tenant_id = ? AND id = ?", tenantID, id).Updates(map[string]interface{}{
		"start_date": k.Start, "end_date": k.End, "notice_deadline": k.NoticeDeadline,
		"next_key_date": k.Next, "next_key_kind": k.NextKind, "dates_confirmed": k.Confirmed, "renewal_type": k.Renewal,
	}).Error
}

// checkDeal checks that the actor may see the deal and that it is with the
// contract's company, and returns the deal's reference.
func (s *Service) checkDeal(tx *gorm.DB, actor profiles.Actor, dealID, accountID uuid.UUID) (string, error) {
	if s.Deals == nil {
		return "", invalid("deals are not set up")
	}
	d, found := s.Deals.Lookup(tx, actor, dealID)
	if !found || !d.Visible {
		return "", invalid("the deal was not found")
	}
	if d.AccountID != accountID {
		return "", invalid("the deal is with another company")
	}
	return d.Reference, nil
}
