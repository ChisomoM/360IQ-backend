// Package esign sends documents for signature to people inside or outside the
// organisation. See docs/EXTERNAL_SIGNING.md.
package esign

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"backend/models"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Envelope statuses.
const (
	StatusDraft           = "DRAFT"
	StatusSent            = "SENT"
	StatusViewed          = "VIEWED"
	StatusPartiallySigned = "PARTIALLY_SIGNED"
	StatusCompleted       = "COMPLETED"
	StatusDeclined        = "DECLINED"
	StatusExpired         = "EXPIRED"
	StatusCancelled       = "CANCELLED"
)

// ActiveStatuses are the statuses in which recipients can still act.
var ActiveStatuses = []string{StatusSent, StatusViewed, StatusPartiallySigned}

func isActive(status string) bool {
	for _, s := range ActiveStatuses {
		if s == status {
			return true
		}
	}
	return false
}

// open reports whether people can still act: active, and not everyone has acted yet.
func open(env *models.ESignEnvelope) bool { return isActive(env.Status) && env.CompletedAt == nil }

// Recipient roles and statuses.
const (
	RoleSigner   = "SIGNER"
	RoleApprover = "APPROVER"
	RoleViewer   = "VIEWER"
	RoleCC       = "CC"

	RWaiting     = "WAITING" // not notified yet: a later step of a sequential order, or a CC
	RSent        = "SENT"
	REmailFailed = "EMAIL_FAILED" // the mail server refused the link email
	RViewed      = "VIEWED"
	RSigned      = "SIGNED"
	RApproved    = "APPROVED"
	RDeclined    = "DECLINED"
	RRejected    = "REJECTED"
	RCopied      = "COPIED" // a CC who received the completed copy
)

// acts reports whether the role must act before the envelope completes.
func acts(role string) bool { return role == RoleSigner || role == RoleApprover }

// done reports whether a recipient has finished their part.
func done(status string) bool {
	switch status {
	case RSigned, RApproved, RDeclined, RRejected:
		return true
	}
	return false
}

// pending reports whether a recipient has a link and has not responded.
func pending(status string) bool {
	return status == RSent || status == RViewed || status == REmailFailed
}

// Signing order and verification.
const (
	OrderParallel   = "PARALLEL"
	OrderSequential = "SEQUENTIAL"

	VerifyEmailCode  = "EMAIL_CODE"
	VerifyLink       = "LINK"
	VerifyAccessCode = "ACCESS_CODE"
	VerifyAppSession = "APP_SESSION" // a signed-in 360IQ user signing their own request
)

// Field types.
const (
	FieldSignature = "SIGNATURE"
	FieldInitials  = "INITIALS"
	FieldDate      = "DATE"
	FieldName      = "NAME"
	FieldText      = "TEXT"
)

// Audit trail events.
const (
	EvCreated        = "CREATED"
	EvSent           = "SENT"
	EvLinkEmailed    = "LINK_EMAILED"
	EvEmailFailed    = "EMAIL_FAILED"
	EvOpened         = "LINK_OPENED"
	EvCodeSent       = "CODE_SENT"
	EvCodeFailed     = "CODE_FAILED"
	EvLocked         = "LOCKED"
	EvVerified       = "VERIFIED"
	EvViewed         = "VIEWED"
	EvSigned         = "SIGNED"
	EvApproved       = "APPROVED"
	EvRejected       = "REJECTED"
	EvDeclined       = "DECLINED"
	EvReminded       = "REMINDED"
	EvResent         = "LINK_RESENT"
	EvEmailReplaced  = "EMAIL_REPLACED"
	EvCancelled      = "CANCELLED"
	EvExpiryWarning  = "EXPIRY_WARNING"
	EvExpired        = "EXPIRED"
	EvAllActed       = "ALL_SIGNED"
	EvCompleted      = "COMPLETED"
	EvContract       = "CONTRACT_UPDATED"
	EvCopyDownloaded = "COPY_DOWNLOADED"
	EvCopyEmailed    = "COPY_EMAILED"
	EvAuditExported  = "AUDIT_DOWNLOADED"
)

// The consent statement and privacy notice a signer accepts. They are
// versioned: the version and a hash of the exact text are stored with each
// signature, so what a person agreed to can be shown later. Change the text
// only together with its version.
const (
	ConsentVersion = "consent-2026-12-01"
	ConsentText    = "I agree to sign this document electronically. My electronic signature has the same effect as my handwritten signature, " +
		"and I agree to receive the document and the signed copy by email."
	PrivacyVersion = "privacy-2026-12-01"
	PrivacyText    = "Your name, email address, IP address and device details are used to send you this document, " +
		"to check that you are the person it was sent to, and to keep a record of the signing that can serve as evidence " +
		"under the Electronic Communications and Transactions Act. The organisation that sent the document is responsible for this data " +
		"under the Data Protection Act. It is kept only as long as the signed record must be kept, then removed. " +
		"You can ask that organisation to see or correct your data."
)

// Purpose is recorded with every send: why signers' personal data is processed.
const Purpose = PrivacyText

func textHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// Errors the handlers map to HTTP answers.
var (
	ErrNotFound    = errors.New("not found")
	ErrInvalid     = errors.New("invalid")
	ErrConflict    = errors.New("conflict")
	ErrForbidden   = errors.New("forbidden")
	ErrLink        = errors.New("link")        // the link is not valid (any reason; never says which)
	ErrSession     = errors.New("session")     // verification is needed (again)
	ErrLocked      = errors.New("locked")      // too many wrong codes
	ErrTooMany     = errors.New("too many")    // too many codes sent
	ErrUnavailable = errors.New("unavailable") // the file could not be read
)

// NotPDF is said whenever a document that is not a PDF is chosen.
const NotPDF = "Only PDF documents can be sent for signature. Save it as PDF and upload it as a new version."

func invalid(format string, args ...interface{}) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

func conflict(format string, args ...interface{}) error {
	return fmt.Errorf("%w: %s", ErrConflict, fmt.Sprintf(format, args...))
}

func tooMany(msg string) error { return fmt.Errorf("%w: %s", ErrTooMany, msg) }

// UserMessage is the text after the error kind, for showing to the user.
func UserMessage(err error) string {
	msg := err.Error()
	for _, k := range []error{ErrInvalid, ErrConflict, ErrTooMany} {
		if i := strings.Index(msg, k.Error()+": "); i >= 0 {
			return msg[i+len(k.Error())+2:]
		}
	}
	return msg
}

// Files reads and writes stored files in the tenant's bucket.
type Files interface {
	Read(tenantID, path string) ([]byte, error)
	Write(tenantID, path string, data []byte, contentType string) error
}

// Attachment is a file sent with an email.
type Attachment struct {
	Name        string
	ContentType string
	Data        []byte
}

// Mail is one email. Bodies hold links and codes, so they are never logged.
type Mail struct {
	To          string
	Subject     string
	HTML        string
	Attachments []Attachment
	// Who the mail is for, used in logs instead of the address, and to mark a
	// failed link email on the recipient.
	TenantID    string
	EnvelopeID  uuid.UUID
	RecipientID uuid.UUID
	Link        bool // carries the recipient's link: a failure leaves them unable to act
}

// Mailer sends email.
type Mailer interface {
	Send(m Mail) error
}

// Versions stores a new version of a document (the existing versioning).
type Versions interface {
	CreateVersion(db *gorm.DB, docID uuid.UUID, v *models.DocumentVersion) error
}

// Contracts is told when a contract's document is fully signed.
type Contracts interface {
	RecordSigned(db *gorm.DB, tenantID string, contractID uuid.UUID, signedAt time.Time, by uuid.UUID, version int, fileHash string) error
}

// Queue runs completion in the background, once per key (River in production).
type Queue interface {
	Enqueue(ctx context.Context, tenantID, key string) error
}

// CompleteTask is the River task name for completion.
const CompleteTask = "esign.complete"

// Service holds the dependencies of external signing.
type Service struct {
	DB          *gorm.DB // the base connection, for public requests and background work
	Files       Files
	Mail        Mailer
	Versions    Versions
	Contracts   Contracts // may be nil
	Queue       Queue     // may be nil: completion then runs in Background
	Keys        Keys
	FrontendURL string
	Now         func() time.Time
	// Background sends mail after the request's transaction; tests run it inline.
	Background func(func())

	CodeTTL         time.Duration // one-time code lifetime
	CodeTries       int           // wrong tries on one code before it stops working
	LockAfter       int           // wrong tries in a row before the recipient is locked out
	LockFor         time.Duration
	CodesPerHour    int
	CodeGap         time.Duration // minimum time between two codes
	SessionTTL      time.Duration
	KeepCompleted   time.Duration // signer personal data on completed envelopes
	KeepIncomplete  time.Duration // signer personal data on declined, expired and cancelled envelopes
	MaxAttachment   int           // larger completed copies are sent as a link only
	MaxReminders    int
	ManualRemindGap time.Duration
	MaxSealAttempts int
}

// NewService returns a service with production defaults.
func NewService(db *gorm.DB, files Files, mail Mailer, versions Versions, contracts Contracts, keys Keys, frontendURL string) *Service {
	return &Service{
		DB: db, Files: files, Mail: mail, Versions: versions, Contracts: contracts, Keys: keys,
		FrontendURL: strings.TrimRight(frontendURL, "/"),
		Now:         func() time.Time { return time.Now().UTC() },
		Background:  func(f func()) { go f() },
		CodeTTL:     10 * time.Minute, CodeTries: 5, LockAfter: 8, LockFor: 30 * time.Minute,
		CodesPerHour: 5, CodeGap: 30 * time.Second, SessionTTL: 2 * time.Hour,
		KeepCompleted: 2555 * 24 * time.Hour, KeepIncomplete: 365 * 24 * time.Hour,
		MaxAttachment: 15 << 20, MaxReminders: 10, ManualRemindGap: 10 * time.Minute, MaxSealAttempts: 8,
	}
}

func (s *Service) db() *gorm.DB { return clean(s.DB) }

func clean(db *gorm.DB) *gorm.DB { return db.Session(&gorm.Session{NewDB: true}) }

// ---- the audit trail ----

// Actor is who caused an event.
type Actor struct {
	Kind   string // SENDER | RECIPIENT | SYSTEM
	UserID *uuid.UUID
	Name   string
	Email  string
	IP     string
	Device string
	Method string // verification method used, for recipient events
}

func system() Actor { return Actor{Kind: "SYSTEM", Name: "360IQ"} }

// PurgedMarker replaces personal data removed by the retention purge.
const PurgedMarker = "[removed]"

func personalHash(e *models.ESignEvent) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s|%s|%s|%s|%s", e.ActorName, e.ActorEmail, e.IP, e.Device, e.Details)
	return hex.EncodeToString(h.Sum(nil))
}

func chainHash(e *models.ESignEvent) string {
	h := sha256.New()
	rid := ""
	if e.RecipientID != nil {
		rid = e.RecipientID.String()
	}
	fmt.Fprintf(h, "%s|%s|%d|%s|%s|%s|%s|%s|%s|%s",
		e.PrevHash, e.EnvelopeID, e.Seq, e.Event, rid, e.ActorKind, e.VerifyMethod, e.DocumentHash,
		e.CreatedAt.UTC().Format(time.RFC3339Nano), e.PersonalHash)
	return hex.EncodeToString(h.Sum(nil))
}

// lockEnvelope takes the envelope row for update; every write to an envelope
// does this first, which orders its events and its state changes.
func lockEnvelope(tx *gorm.DB, tenantID string, id uuid.UUID) (*models.ESignEnvelope, error) {
	var env models.ESignEnvelope
	if err := clean(tx).Clauses(clause.Locking{Strength: "UPDATE"}).Where("tenant_id = ? AND id = ?", tenantID, id).First(&env).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &env, nil
}

// event appends to the envelope's audit trail. The caller holds the envelope lock.
// Recipient and system events are also written to audit_logs; sender actions are
// written there by the audit middleware.
func (s *Service) event(tx *gorm.DB, env *models.ESignEnvelope, rec *models.ESignRecipient, a Actor, name string, details map[string]interface{}) error {
	var last models.ESignEvent
	if err := clean(tx).Where("envelope_id = ?", env.ID).Order("seq DESC").Limit(1).Find(&last).Error; err != nil {
		return err
	}
	if details == nil {
		details = map[string]interface{}{}
	}
	b, _ := json.Marshal(details)
	docHash := env.OriginalHash
	if env.FinalHash != "" {
		docHash = env.FinalHash
	}
	e := models.ESignEvent{
		ID: uuid.New(), TenantID: env.TenantID, EnvelopeID: env.ID, Seq: last.Seq + 1, Event: name,
		ActorKind: a.Kind, ActorUserID: a.UserID, ActorName: clip(a.Name, 200), ActorEmail: clip(a.Email, 254),
		IP: clip(a.IP, 64), Device: clip(a.Device, 400), VerifyMethod: a.Method, DocumentHash: docHash,
		Details: string(b), PrevHash: last.Hash, CreatedAt: s.Now().Truncate(time.Microsecond), // the precision Postgres keeps
	}
	if rec != nil {
		rid := rec.ID
		e.RecipientID = &rid
	}
	e.PersonalHash = personalHash(&e)
	e.Hash = chainHash(&e)
	if err := clean(tx).Create(&e).Error; err != nil {
		return err
	}
	if a.Kind == "SENDER" {
		return nil
	}
	ad := map[string]interface{}{"envelope_id": env.ID, "document_id": env.DocumentID, "event_seq": e.Seq}
	if rec != nil {
		ad["recipient_id"] = rec.ID
		ad["role"] = rec.Role
	}
	ab, _ := json.Marshal(ad)
	row := models.AuditLog{
		TenantBaseModel: models.TenantBaseModel{TenantID: env.TenantID},
		Action:          "ESIGN_" + name, Resource: "esign", ResourceID: env.ID.String(), Details: string(ab),
		IPAddress: clip(a.IP, 64), UserAgent: clip(a.Device, 400),
	}
	return clean(tx).Omit("UserID").Create(&row).Error
}

// VerifyChain checks that no event of an envelope was removed or changed. Events
// whose personal fields were purged are checked through their kept personal hash.
func VerifyChain(events []models.ESignEvent) bool {
	prev := ""
	for i := range events {
		e := events[i]
		if e.PrevHash != prev || chainHash(&e) != e.Hash {
			return false
		}
		if !e.Purged && personalHash(&e) != e.PersonalHash {
			return false
		}
		prev = e.Hash
	}
	return true
}

// ---- outgoing mail, sent after the transaction commits ----

type outbox struct{ mails []Mail }

func (o *outbox) add(m Mail) { o.mails = append(o.mails, m) }

func (s *Service) flush(o *outbox) {
	if s.Mail == nil || len(o.mails) == 0 {
		return
	}
	mails := o.mails
	s.Background(func() {
		for _, m := range mails {
			if err := s.Mail.Send(m); err != nil {
				// never the address or the body
				log.Printf("esign: email for recipient %s of envelope %s failed: %v", m.RecipientID, m.EnvelopeID, err)
				if m.Link {
					s.emailFailed(m)
				}
			}
		}
	})
}

// emailFailed marks a recipient whose link email the mail server refused, so
// the sender sees it and can resend or replace the address.
func (s *Service) emailFailed(m Mail) {
	if s.DB == nil {
		return
	}
	err := s.db().Transaction(func(tx *gorm.DB) error {
		env, err := lockEnvelope(tx, m.TenantID, m.EnvelopeID)
		if err != nil {
			return err
		}
		var r models.ESignRecipient
		if err := clean(tx).Where("envelope_id = ? AND id = ?", env.ID, m.RecipientID).First(&r).Error; err != nil {
			return err
		}
		if r.Status == RSent {
			if err := clean(tx).Model(&models.ESignRecipient{}).Where("id = ?", r.ID).Update("status", REmailFailed).Error; err != nil {
				return err
			}
		}
		if err := s.event(tx, env, &r, system(), EvEmailFailed, map[string]interface{}{"to": r.Email}); err != nil {
			return err
		}
		return s.notifySender(tx, env, nil, "EMAIL_FAILED", "The email to "+r.Name+" for "+env.Title+" could not be sent. Check the address and resend.", false)
	})
	if err != nil {
		log.Printf("esign: recording a failed email for envelope %s: %v", m.EnvelopeID, err)
	}
}

// ---- sender notifications ----

func (s *Service) notifySender(tx *gorm.DB, env *models.ESignEnvelope, o *outbox, kind, text string, email bool) error {
	n := models.ESignNotification{
		TenantBaseModel: models.TenantBaseModel{TenantID: env.TenantID},
		UserID:          env.SenderID, EnvelopeID: env.ID, DocumentID: env.DocumentID, Kind: kind, Text: clip(text, 400),
	}
	if err := clean(tx).Create(&n).Error; err != nil {
		return err
	}
	if !email || o == nil {
		return nil
	}
	var u models.User
	if err := clean(tx).Where("id = ?", env.SenderID).First(&u).Error; err != nil || u.Email == "" {
		return nil
	}
	o.add(senderMail(s, env, u, kind, text))
	return nil
}

// ---- small helpers ----

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func squash(s string) string { return strings.Join(strings.Fields(s), " ") }

// EmailHint shows enough of an address to recognise it: j***@example.com.
func EmailHint(email string) string {
	at := strings.LastIndex(email, "@")
	if at < 1 {
		return "***"
	}
	return email[:1] + "***" + email[at:]
}

func fmtDate(t time.Time) string { return t.UTC().Format("2 Jan 2006") }

func (s *Service) link(token string) string { return s.FrontendURL + "/sign#" + token }

// VerifyURL is the public page that checks a sealed file.
func (s *Service) VerifyURL() string { return s.FrontendURL + "/sign/verify" }

func orgName(db *gorm.DB, tenantID string) string {
	var name string
	clean(db).Model(&models.Tenant{}).Where("id::text = ? OR LOWER(name) = LOWER(?)", tenantID, tenantID).Limit(1).Pluck("name", &name)
	return name
}

func loadRecipients(db *gorm.DB, envID uuid.UUID) ([]models.ESignRecipient, error) {
	var rs []models.ESignRecipient
	err := clean(db).Where("envelope_id = ?", envID).Order("routing_order ASC, created_at ASC, id ASC").Find(&rs).Error
	return rs, err
}

func loadFields(db *gorm.DB, envID uuid.UUID) ([]models.ESignField, error) {
	var fs []models.ESignField
	err := clean(db).Where("envelope_id = ?", envID).Order("page ASC, y ASC, x ASC").Find(&fs).Error
	return fs, err
}

func loadEvents(db *gorm.DB, envID uuid.UUID) ([]models.ESignEvent, error) {
	var es []models.ESignEvent
	err := clean(db).Where("envelope_id = ?", envID).Order("seq ASC").Find(&es).Error
	return es, err
}
