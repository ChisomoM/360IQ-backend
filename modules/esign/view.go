package esign

import (
	"encoding/json"
	"strings"
	"time"

	"backend/models"
	"backend/services"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// RecipientView is a recipient as the sender sees it.
type RecipientView struct {
	ID             uuid.UUID  `json:"id"`
	Name           string     `json:"name"`
	Email          string     `json:"email"`
	Role           string     `json:"role"`
	Order          int        `json:"order"`
	Status         string     `json:"status"`
	StatusAt       *time.Time `json:"status_at"`
	NotifiedAt     *time.Time `json:"notified_at"`
	ViewedAt       *time.Time `json:"viewed_at"`
	CompletedAt    *time.Time `json:"completed_at"`
	VerifiedBy     string     `json:"verified_by"`
	DeclineReason  string     `json:"decline_reason"`
	LastRemindedAt *time.Time `json:"last_reminded_at"`
	Reminders      int        `json:"reminders"`
	LockedUntil    *time.Time `json:"locked_until"`
	UserID         *uuid.UUID `json:"user_id"`
	ContactID      *uuid.UUID `json:"contact_id"`
}

// EnvelopeView is an envelope with its people, fields and trail.
type EnvelopeView struct {
	models.ESignEnvelope
	Recipients    []RecipientView     `json:"recipients"`
	Fields        []models.ESignField `json:"fields"`
	Events        []models.ESignEvent `json:"events,omitempty"`
	ChainVerified bool                `json:"chain_verified"`
	CanManage     bool                `json:"can_manage"`
	// DocumentChanged: a new version of the document was uploaded after sending.
	// The envelope keeps the pinned version; the sender may cancel and resend.
	DocumentChanged bool `json:"document_changed"`
	// Sealing: everyone has acted and the sealed copy is being made.
	Sealing bool `json:"sealing"`
}

func (s *Service) decorate(db *gorm.DB, v *EnvelopeView) {
	v.Sealing = v.CompletedAt != nil && v.Status != StatusCompleted
	if isActive(v.Status) && v.CompletedAt == nil {
		var doc models.Document
		if clean(db).Select("version", "file_hash").Where("id = ?", v.DocumentID).First(&doc).Error == nil {
			v.DocumentChanged = doc.Version != v.OriginalVersion || (doc.FileHash != "" && doc.FileHash != v.OriginalHash)
		}
	}
}

func statusAt(r models.ESignRecipient) *time.Time {
	switch {
	case r.CompletedAt != nil:
		return r.CompletedAt
	case r.ViewedAt != nil:
		return r.ViewedAt
	case r.NotifiedAt != nil:
		return r.NotifiedAt
	}
	t := r.CreatedAt
	return &t
}

func recipientViews(recs []models.ESignRecipient) []RecipientView {
	out := []RecipientView{}
	for _, r := range recs {
		out = append(out, RecipientView{
			ID: r.ID, Name: r.Name, Email: r.Email, Role: r.Role, Order: r.Order, Status: r.Status, StatusAt: statusAt(r),
			NotifiedAt: r.NotifiedAt, ViewedAt: r.ViewedAt, CompletedAt: r.CompletedAt, VerifiedBy: r.VerifiedBy,
			DeclineReason: r.DeclineReason, LastRemindedAt: r.LastRemindedAt, Reminders: r.Reminders, LockedUntil: r.LockedUntil,
			UserID: r.UserID, ContactID: r.ContactID,
		})
	}
	return out
}

// Detail returns one envelope for the sender, with its audit trail.
func (s *Service) Detail(db *gorm.DB, a Sender, id uuid.UUID) (*EnvelopeView, error) {
	env, err := s.Open(db, a, id)
	if err != nil {
		return nil, err
	}
	recs, err := loadRecipients(db, id)
	if err != nil {
		return nil, err
	}
	fields, err := loadFields(db, id)
	if err != nil {
		return nil, err
	}
	events, err := loadEvents(db, id)
	if err != nil {
		return nil, err
	}
	v := &EnvelopeView{ESignEnvelope: *env, Recipients: recipientViews(recs), Fields: fields, Events: events,
		ChainVerified: VerifyChain(events), CanManage: true}
	s.decorate(db, v)
	return v, nil
}

// List returns the envelopes on a document (or a contract's document), newest first.
func (s *Service) List(db *gorm.DB, a Sender, documentID uuid.UUID) ([]EnvelopeView, error) {
	if _, err := loadDocument(db, a, documentID); err != nil {
		return nil, err
	}
	var envs []models.ESignEnvelope
	if err := clean(db).Where("tenant_id = ? AND document_id = ?", a.TenantID, documentID).Order("created_at DESC").Limit(50).Find(&envs).Error; err != nil {
		return nil, err
	}
	out := []EnvelopeView{}
	for _, e := range envs {
		recs, err := loadRecipients(db, e.ID)
		if err != nil {
			return nil, err
		}
		v := EnvelopeView{ESignEnvelope: e, Recipients: recipientViews(recs), Fields: []models.ESignField{}, CanManage: true}
		s.decorate(db, &v)
		out = append(out, v)
	}
	return out, nil
}

// ContractDocument returns the document of a contract the sender may open.
func (s *Service) ContractDocument(db *gorm.DB, a Sender, contractID uuid.UUID) (uuid.UUID, error) {
	var c models.Contract
	if err := clean(db).Where("tenant_id = ? AND id = ?", a.TenantID, contractID).First(&c).Error; err != nil {
		return uuid.Nil, ErrNotFound
	}
	if _, err := loadDocument(db, a, c.DocumentID); err != nil {
		return uuid.Nil, ErrNotFound
	}
	return c.DocumentID, nil
}

// ExportAudit returns the audit trail as JSON, and records the download.
func (s *Service) ExportAudit(db *gorm.DB, a Sender, id uuid.UUID) ([]byte, error) {
	env, err := s.Open(db, a, id)
	if err != nil {
		return nil, err
	}
	if env.Status != StatusDraft {
		_ = clean(db).Transaction(func(tx *gorm.DB) error {
			locked, err := lockEnvelope(tx, a.TenantID, id)
			if err != nil {
				return err
			}
			return s.event(tx, locked, nil, a.actor(), EvAuditExported, map[string]interface{}{"format": "json"})
		})
	}
	ex, err := s.auditExport(db, env)
	if err != nil {
		return nil, err
	}
	return json.MarshalIndent(ex, "", "  ")
}

// AuditPDF returns the audit trail as a certificate PDF (the companion page).
func (s *Service) AuditPDF(db *gorm.DB, a Sender, id uuid.UUID) ([]byte, error) {
	env, err := s.Open(db, a, id)
	if err != nil {
		return nil, err
	}
	ex, err := s.auditExport(db, env)
	if err != nil {
		return nil, err
	}
	when := s.Now()
	if env.CompletedAt != nil {
		when = *env.CompletedAt
	}
	cert := s.certificate(ex, when)
	return CertificatePDF(cert)
}

// SignedFile returns the sealed PDF of a completed envelope (or the original while in progress).
func (s *Service) SignedFile(db *gorm.DB, a Sender, id uuid.UUID) ([]byte, string, error) {
	env, err := s.Open(db, a, id)
	if err != nil {
		return nil, "", err
	}
	path, want, name := env.OriginalPath, env.OriginalHash, safeFileName(env.Title)+".pdf"
	if env.Status == StatusCompleted {
		path, want, name = env.FinalPath, env.FinalHash, safeFileName(env.Title)+" (signed).pdf"
	}
	if path == "" {
		return nil, "", conflict("this request has not been sent")
	}
	data, err := s.Files.Read(a.TenantID, path)
	if err != nil {
		return nil, "", ErrUnavailable
	}
	if SHA256Hex(data) != want {
		return nil, "", conflict("the stored file does not match the recorded hash")
	}
	return data, name, nil
}

// Person is a suggestion when adding people.
type Person struct {
	Source    string     `json:"source"` // USER | CONTACT
	Name      string     `json:"name"`
	Email     string     `json:"email"`
	Company   string     `json:"company,omitempty"`
	UserID    *uuid.UUID `json:"user_id,omitempty"`
	ContactID *uuid.UUID `json:"contact_id,omitempty"`
	// ContractSignerID is set when the person is a signer named on the contract.
	ContractSignerID *uuid.UUID `json:"contract_signer_id,omitempty"`
}

// ContractSigners returns the people named as signers on a contract, to
// prefill the recipients when it is sent for signature.
func (s *Service) ContractSigners(db *gorm.DB, a Sender, contractID uuid.UUID, masked bool) ([]Person, error) {
	if _, err := s.ContractDocument(db, a, contractID); err != nil {
		return nil, err
	}
	type row struct {
		ID        uuid.UUID
		ContactID uuid.UUID
		FirstName string
		LastName  string
		Email     string
		Company   string
	}
	var rows []row
	if err := clean(db).Table("contract_signers").
		Select("contract_signers.id, contract_signers.contact_id, contacts.first_name, contacts.last_name, contacts.email, accounts.name AS company").
		Joins("JOIN contacts ON contacts.id = contract_signers.contact_id").
		Joins("LEFT JOIN accounts ON accounts.id = contacts.account_id").
		Where("contract_signers.tenant_id = ? AND contract_signers.contract_id = ? AND contract_signers.deleted_at IS NULL", a.TenantID, contractID).
		Order("contract_signers.created_at ASC").Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := []Person{}
	for _, r := range rows {
		cid, sid := r.ContactID, r.ID
		email := r.Email
		if masked && email != "" {
			email = EmailHint(email)
		}
		out = append(out, Person{Source: "CONTACT", Name: squash(r.FirstName + " " + r.LastName), Email: email, Company: r.Company, ContactID: &cid, ContractSignerID: &sid})
	}
	return out, nil
}

// InboxItem is a request waiting for the signed-in user.
type InboxItem struct {
	EnvelopeID  uuid.UUID  `json:"envelope_id"`
	RecipientID uuid.UUID  `json:"recipient_id"`
	DocumentID  uuid.UUID  `json:"document_id"`
	Title       string     `json:"title"`
	SenderName  string     `json:"sender_name"`
	Role        string     `json:"role"`
	Status      string     `json:"status"`
	Envelope    string     `json:"envelope_status"`
	SentAt      *time.Time `json:"sent_at"`
	ExpiresAt   *time.Time `json:"expires_at"`
}

// Inbox lists the envelopes in which the signed-in user is a recipient with a
// link: what they still have to do first, then what they finished recently.
func (s *Service) Inbox(db *gorm.DB, a Sender) ([]InboxItem, error) {
	if a.User == nil {
		return nil, ErrForbidden
	}
	var rows []struct {
		models.ESignRecipient
		Title      string
		SenderName string
		DocumentID uuid.UUID
		EnvStatus  string
		SentAt     *time.Time
		ExpiresAt  *time.Time
	}
	err := clean(db).Table("esign_recipients").
		Select("esign_recipients.*, e.title, e.sender_name, e.document_id, e.status AS env_status, e.sent_at, e.expires_at").
		Joins("JOIN esign_envelopes e ON e.id = esign_recipients.envelope_id AND e.deleted_at IS NULL").
		Where("esign_recipients.tenant_id = ? AND esign_recipients.deleted_at IS NULL AND esign_recipients.token_hash <> '' AND esign_recipients.role <> ?", a.TenantID, RoleCC).
		Where("esign_recipients.user_id = ? OR LOWER(esign_recipients.email) = LOWER(?)", a.UserID, strings.TrimSpace(a.User.Email)).
		Where("e.status IN ?", append(append([]string{}, ActiveStatuses...), StatusCompleted)).
		Order("e.sent_at DESC").Limit(100).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := []InboxItem{}
	for _, r := range rows {
		out = append(out, InboxItem{EnvelopeID: r.EnvelopeID, RecipientID: r.ID, DocumentID: r.DocumentID, Title: r.Title, SenderName: r.SenderName,
			Role: r.Role, Status: r.Status, Envelope: r.EnvStatus, SentAt: r.SentAt, ExpiresAt: r.ExpiresAt})
	}
	return out, nil
}

// Suggest finds users and ProfileIQ people by name or email. Contacts' addresses
// are hidden from people without access to sensitive ProfileIQ data; the server
// fills them in on send.
func (s *Service) Suggest(db *gorm.DB, a Sender, q string, masked bool) ([]Person, error) {
	q = strings.TrimSpace(q)
	out := []Person{}
	if len([]rune(q)) < 2 {
		return out, nil
	}
	like := "%" + strings.ToLower(strings.NewReplacer("%", `\%`, "_", `\_`).Replace(q)) + "%"
	var users []models.User
	if err := clean(db).Where("tenant_id = ? AND (LOWER(first_name || ' ' || last_name) LIKE ? OR LOWER(email) LIKE ?)", a.TenantID, like, like).
		Order("first_name ASC").Limit(8).Find(&users).Error; err != nil {
		return nil, err
	}
	for _, u := range users {
		id := u.ID
		out = append(out, Person{Source: "USER", Name: squash(u.FirstName + " " + u.LastName), Email: u.Email, UserID: &id})
	}
	type row struct {
		ID        uuid.UUID
		FirstName string
		LastName  string
		Email     string
		Company   string
	}
	var rows []row
	if err := clean(db).Table("contacts").
		Select("contacts.id, contacts.first_name, contacts.last_name, contacts.email, accounts.name AS company").
		Joins("LEFT JOIN accounts ON accounts.id = contacts.account_id").
		Where("contacts.tenant_id = ? AND contacts.deleted_at IS NULL AND contacts.merged_into_id IS NULL AND contacts.email <> ''", a.TenantID).
		Where("LOWER(contacts.first_name || ' ' || contacts.last_name) LIKE ? OR LOWER(contacts.email) LIKE ?", like, like).
		Order("contacts.first_name ASC").Limit(8).Scan(&rows).Error; err != nil {
		return nil, err
	}
	for _, r := range rows {
		id := r.ID
		email := r.Email
		if masked {
			email = EmailHint(email)
		}
		out = append(out, Person{Source: "CONTACT", Name: squash(r.FirstName + " " + r.LastName), Email: email, Company: r.Company, ContactID: &id})
	}
	return out, nil
}

// Notifications returns the sender's recent signing notifications.
func (s *Service) Notifications(db *gorm.DB, a Sender, unreadOnly bool) ([]models.ESignNotification, int64, error) {
	var out []models.ESignNotification
	q := clean(db).Where("tenant_id = ? AND user_id = ?", a.TenantID, a.UserID)
	if unreadOnly {
		q = q.Where("read_at IS NULL")
	}
	if err := q.Order("created_at DESC").Limit(50).Find(&out).Error; err != nil {
		return nil, 0, err
	}
	var unread int64
	clean(db).Model(&models.ESignNotification{}).Where("tenant_id = ? AND user_id = ? AND read_at IS NULL", a.TenantID, a.UserID).Count(&unread)
	return out, unread, nil
}

// MarkRead marks one notification, or all when id is nil, as read.
func (s *Service) MarkRead(db *gorm.DB, a Sender, id *uuid.UUID) error {
	q := clean(db).Model(&models.ESignNotification{}).Where("tenant_id = ? AND user_id = ? AND read_at IS NULL", a.TenantID, a.UserID)
	if id != nil {
		q = q.Where("id = ?", *id)
	}
	return q.Update("read_at", s.Now()).Error
}

// HasPermission reports whether the user holds a permission code.
func HasPermission(db *gorm.DB, u *models.User, code string) bool {
	return u != nil && services.UserHasPermission(clean(db), u, code)
}
