package esign

import (
	"bytes"
	"errors"
	"net/mail"
	"path/filepath"
	"strings"
	"time"

	"backend/models"
	"backend/services"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Sender is the signed-in person sending or managing an envelope.
type Sender struct {
	UserID   uuid.UUID
	TenantID string
	User     *models.User
	IP       string
	Device   string
}

func (a Sender) actor() Actor {
	uid := a.UserID
	name, email := "", ""
	if a.User != nil {
		name = squash(a.User.FirstName + " " + a.User.LastName)
		email = a.User.Email
	}
	return Actor{Kind: "SENDER", UserID: &uid, Name: name, Email: email, IP: a.IP, Device: a.Device}
}

// RecipientInput is one person in a send request. Key is the client's id for
// the recipient, used by fields to say whose they are.
type RecipientInput struct {
	Key       string     `json:"key"`
	Name      string     `json:"name"`
	Email     string     `json:"email"`
	Role      string     `json:"role"`
	Order     int        `json:"order"`
	UserID    *uuid.UUID `json:"user_id"`
	ContactID *uuid.UUID `json:"contact_id"`
	// ContractSignerID is the contract signer this person stands for (prefilled on a contract).
	ContractSignerID *uuid.UUID `json:"contract_signer_id"`
	AccessCode       string     `json:"access_code"`
}

// FieldInput is one field in a send request.
type FieldInput struct {
	RecipientKey string  `json:"recipient_key"`
	Type         string  `json:"type"`
	Page         int     `json:"page"`
	X            float64 `json:"x"`
	Y            float64 `json:"y"`
	W            float64 `json:"w"`
	H            float64 `json:"h"`
	Required     *bool   `json:"required"`
	Label        string  `json:"label"`
}

// EnvelopeInput creates or replaces a draft.
type EnvelopeInput struct {
	DocumentID   uuid.UUID        `json:"document_id"`
	ContractID   *uuid.UUID       `json:"contract_id"`
	Title        string           `json:"title"`
	Message      string           `json:"message"`
	SigningOrder string           `json:"signing_order"`
	VerifyMethod string           `json:"verify_method"`
	ExpiryDays   int              `json:"expiry_days"`
	WarnDays     *int             `json:"warn_days"`
	RemindEvery  *int             `json:"remind_every"`
	Recipients   []RecipientInput `json:"recipients"`
	Fields       []FieldInput     `json:"fields"`
}

const (
	maxRecipients = 30
	maxFields     = 300
	maxMessage    = 2000
)

var validRoles = map[string]bool{RoleSigner: true, RoleApprover: true, RoleViewer: true, RoleCC: true}
var validFields = map[string]bool{FieldSignature: true, FieldInitials: true, FieldDate: true, FieldName: true, FieldText: true}

// CleanEmail checks an address and returns it trimmed and lower-cased.
func CleanEmail(s string) (string, error) {
	s = strings.TrimSpace(s)
	a, err := mail.ParseAddress(s)
	if err != nil || a.Address != s || len(s) > 254 || !strings.Contains(s[strings.LastIndex(s, "@"):], ".") {
		return "", invalid("%q is not a valid email address", clip(s, 60))
	}
	return strings.ToLower(s), nil
}

// loadDocument loads a document the sender may open.
func loadDocument(db *gorm.DB, a Sender, id uuid.UUID) (*models.Document, error) {
	var d models.Document
	if err := clean(db).Where("tenant_id = ? AND id = ?", a.TenantID, id).First(&d).Error; err != nil {
		return nil, ErrNotFound
	}
	if a.User == nil || !services.CanAccessDocument(clean(db), a.User, &d) {
		return nil, ErrNotFound // a document the sender may not open does not exist for them
	}
	return &d, nil
}

func isPDFName(doc *models.Document) bool {
	return strings.EqualFold(filepath.Ext(doc.FileName), ".pdf") || strings.EqualFold(filepath.Ext(doc.FilePath), ".pdf") ||
		strings.Contains(strings.ToLower(doc.FileType), "pdf")
}

// normalize checks the input and returns the rows to store. Field pages are
// checked against the file when the envelope is sent.
func normalize(db *gorm.DB, a Sender, in *EnvelopeInput, keys Keys) (env models.ESignEnvelope, recs []models.ESignRecipient, fields []models.ESignField, err error) {
	in.Title = squash(in.Title)
	if len([]rune(in.Title)) > 200 {
		in.Title = clip(in.Title, 200)
	}
	in.Message = strings.TrimSpace(in.Message)
	if len([]rune(in.Message)) > maxMessage {
		return env, nil, nil, invalid("the message is longer than %d characters", maxMessage)
	}
	st, err := normalizeSettings(in)
	if err != nil {
		return env, nil, nil, err
	}
	if len(in.Recipients) == 0 {
		return env, nil, nil, invalid("add at least one person")
	}
	if len(in.Recipients) > maxRecipients {
		return env, nil, nil, invalid("at most %d people", maxRecipients)
	}
	if len(in.Fields) > maxFields {
		return env, nil, nil, invalid("at most %d fields", maxFields)
	}
	envID := uuid.New()
	recs, byKey, err := normalizeRecipients(db, a, in.Recipients, st, envID, keys)
	if err != nil {
		return env, nil, nil, err
	}
	if fields, err = normalizeFields(in.Fields, recs, byKey, a.TenantID, envID); err != nil {
		return env, nil, nil, err
	}
	env = models.ESignEnvelope{
		TenantBaseModel: models.TenantBaseModel{BaseModel: models.BaseModel{ID: envID}, TenantID: a.TenantID},
		DocumentID:      in.DocumentID, ContractID: in.ContractID, SenderID: a.UserID, SenderName: senderName(a),
		Title: in.Title, Message: in.Message, Status: StatusDraft, SigningOrder: st.order, VerifyMethod: st.verify,
		ExpiryDays: st.expiry, WarnDays: st.warn, RemindEvery: st.remind,
	}
	return env, recs, fields, nil
}

// envelopeSettings are the checked signing order, verification and timing.
type envelopeSettings struct {
	order, verify        string
	expiry, warn, remind int
}

// normalizeSettings applies the defaults and checks the ranges. A warning that
// does not fit before the expiry is moved earlier, not refused.
func normalizeSettings(in *EnvelopeInput) (st envelopeSettings, err error) {
	st.order = strings.ToUpper(strings.TrimSpace(in.SigningOrder))
	if st.order == "" {
		st.order = OrderParallel
	}
	if st.order != OrderParallel && st.order != OrderSequential {
		return st, invalid("choose parallel or sequential signing")
	}
	st.verify = strings.ToUpper(strings.TrimSpace(in.VerifyMethod))
	if st.verify == "" {
		st.verify = VerifyEmailCode
	}
	if st.verify != VerifyEmailCode && st.verify != VerifyLink && st.verify != VerifyAccessCode {
		return st, invalid("choose how signers are verified")
	}
	st.expiry = in.ExpiryDays
	if st.expiry == 0 {
		st.expiry = 14
	}
	if st.expiry < 1 || st.expiry > 120 {
		return st, invalid("the expiry must be between 1 and 120 days")
	}
	st.warn = 2
	if in.WarnDays != nil {
		st.warn = *in.WarnDays
	}
	if st.warn < 0 || st.warn >= st.expiry {
		st.warn = 0
		if st.expiry > 1 {
			st.warn = 1
		}
	}
	st.remind = 3
	if in.RemindEvery != nil {
		st.remind = *in.RemindEvery
	}
	if st.remind < 0 || st.remind > 30 {
		return st, invalid("automatic reminders must be every 1 to 30 days, or off")
	}
	return st, nil
}

// normalizeRecipients checks each person and returns their rows, and the index
// of each request key so fields can be matched to people.
func normalizeRecipients(db *gorm.DB, a Sender, in []RecipientInput, st envelopeSettings, envID uuid.UUID, keys Keys) ([]models.ESignRecipient, map[string]int, error) {
	var recs []models.ESignRecipient
	byKey := map[string]int{}
	seen := map[string]bool{}
	acting := 0
	for i, r := range in {
		key := strings.TrimSpace(r.Key)
		if key == "" {
			return nil, nil, invalid("each person needs a key")
		}
		if _, dup := byKey[key]; dup {
			return nil, nil, invalid("two people have the same key")
		}
		byKey[key] = i
		role := strings.ToUpper(strings.TrimSpace(r.Role))
		if role == "" {
			role = RoleSigner
		}
		if !validRoles[role] {
			return nil, nil, invalid("unknown role %q", clip(r.Role, 20))
		}
		name, email, err := resolveIdentity(db, a.TenantID, r)
		if err != nil {
			return nil, nil, err
		}
		if name == "" {
			return nil, nil, invalid("each person needs a name")
		}
		if len([]rune(name)) > 120 {
			return nil, nil, invalid("a name is longer than 120 characters")
		}
		email, err = CleanEmail(email)
		if err != nil {
			return nil, nil, err
		}
		if seen[role+"|"+email] {
			return nil, nil, invalid("%s is added twice with the same role", email)
		}
		seen[role+"|"+email] = true
		ord := r.Order
		if st.order == OrderParallel || ord < 1 {
			ord = 1
		}
		if ord > maxRecipients {
			return nil, nil, invalid("the signing order must be between 1 and %d", maxRecipients)
		}
		rec := models.ESignRecipient{
			TenantBaseModel: models.TenantBaseModel{BaseModel: models.BaseModel{ID: uuid.New()}, TenantID: a.TenantID},
			EnvelopeID:      envID, Name: name, Email: email, Role: role, Order: ord, UserID: r.UserID, ContactID: r.ContactID,
			ContractSignerID: r.ContractSignerID, Status: RWaiting,
		}
		if acts(role) {
			acting++
		}
		if st.verify == VerifyAccessCode && role != RoleCC {
			code := normalizeCode(r.AccessCode)
			if len(code) < 4 || len(code) > 32 {
				return nil, nil, invalid("set an access code of 4 to 32 characters for %s", name)
			}
			rec.AccessCodeHash = keys.CodeHash(rec.ID, code)
		}
		recs = append(recs, rec)
	}
	if acting == 0 {
		return nil, nil, invalid("add at least one signer or approver")
	}
	return recs, byKey, nil
}

// resolveIdentity returns a person's name and address. A person picked from
// ProfileIQ or the users list takes them from the record unless typed in.
func resolveIdentity(db *gorm.DB, tenantID string, r RecipientInput) (name, email string, err error) {
	name, email = squash(r.Name), r.Email
	// a person picked from ProfileIQ or the users list: take the address from the record
	if r.ContactID != nil {
		var c models.Contact
		if err := clean(db).Where("tenant_id = ? AND id = ? AND merged_into_id IS NULL", tenantID, *r.ContactID).First(&c).Error; err != nil {
			return "", "", invalid("a person was not found among your contacts")
		}
		if strings.TrimSpace(email) == "" || strings.Contains(email, "***") {
			email = c.Email
		}
		if name == "" {
			name = squash(c.FirstName + " " + c.LastName)
		}
	}
	if r.UserID != nil {
		var u models.User
		if err := clean(db).Where("tenant_id = ? AND id = ?", tenantID, *r.UserID).First(&u).Error; err != nil {
			return "", "", invalid("a person was not found among your users")
		}
		if strings.TrimSpace(email) == "" {
			email = u.Email
		}
		if name == "" {
			name = squash(u.FirstName + " " + u.LastName)
		}
	}
	return name, email, nil
}

// normalizeFields checks each field and ties it to its signer.
func normalizeFields(in []FieldInput, recs []models.ESignRecipient, byKey map[string]int, tenantID string, envID uuid.UUID) ([]models.ESignField, error) {
	var fields []models.ESignField
	for _, f := range in {
		i, ok := byKey[strings.TrimSpace(f.RecipientKey)]
		if !ok {
			return nil, invalid("a field belongs to nobody on the list")
		}
		rec := recs[i]
		if rec.Role != RoleSigner {
			return nil, invalid("only signers fill fields; %s is %s", rec.Name, strings.ToLower(rec.Role))
		}
		t := strings.ToUpper(strings.TrimSpace(f.Type))
		if !validFields[t] {
			return nil, invalid("unknown field type %q", clip(f.Type, 20))
		}
		if f.Page < 1 || f.Page > 5000 {
			return nil, invalid("a field is on a page that does not exist")
		}
		if f.W < 0.01 || f.H < 0.005 || f.X < 0 || f.Y < 0 || f.X+f.W > 1.0001 || f.Y+f.H > 1.0001 {
			return nil, invalid("a field is outside the page")
		}
		req := true
		if f.Required != nil && t != FieldSignature {
			req = *f.Required // a signature field is always required
		}
		fields = append(fields, models.ESignField{
			TenantBaseModel: models.TenantBaseModel{TenantID: tenantID},
			EnvelopeID:      envID, RecipientID: rec.ID, Type: t, Page: f.Page, X: f.X, Y: f.Y, W: f.W, H: f.H,
			Required: req, Label: clip(squash(f.Label), 60),
		})
	}

	return fields, nil
}

// senderName is the name shown to recipients: the sender's name, or their email.
func senderName(a Sender) string {
	if a.User == nil {
		return ""
	}
	if n := squash(a.User.FirstName + " " + a.User.LastName); n != "" {
		return n
	}
	return a.User.Email
}

// checkReady applies the rules that hold at send time.
func checkReady(recs []models.ESignRecipient, fields []models.ESignField, pages int) error {
	hasSig := map[uuid.UUID]bool{}
	for _, f := range fields {
		if f.Page > pages {
			return invalid("a field is on page %d, but the document has %d pages", f.Page, pages)
		}
		if f.Type == FieldSignature {
			hasSig[f.RecipientID] = true
		}
	}
	for _, r := range recs {
		if r.Role == RoleSigner && !hasSig[r.ID] {
			return invalid("place at least one signature field for %s", r.Name)
		}
	}
	return nil
}

// resolveContract finds the contract on the document, if there is one.
func resolveContract(db *gorm.DB, tenantID string, docID uuid.UUID, given *uuid.UUID) (*uuid.UUID, error) {
	var c models.Contract
	q := clean(db).Where("tenant_id = ? AND document_id = ?", tenantID, docID)
	if given != nil {
		q = q.Where("id = ?", *given)
	}
	if err := q.First(&c).Error; err != nil {
		if given != nil {
			return nil, invalid("the contract was not found on this document")
		}
		return nil, nil
	}
	id := c.ID
	return &id, nil
}

// CreateDraft saves an envelope as a draft.
func (s *Service) CreateDraft(db *gorm.DB, a Sender, in EnvelopeInput) (*models.ESignEnvelope, error) {
	doc, err := loadDocument(db, a, in.DocumentID)
	if err != nil {
		return nil, invalid("the document was not found")
	}
	if !isPDFName(doc) {
		return nil, invalid(NotPDF)
	}
	env, recs, fields, err := normalize(db, a, &in, s.Keys)
	if err != nil {
		return nil, err
	}
	if env.Title == "" {
		env.Title = doc.Title
	}
	cid, err := resolveContract(db, a.TenantID, doc.ID, in.ContractID)
	if err != nil {
		return nil, err
	}
	env.ContractID = cid
	if err := checkContractSigners(db, a.TenantID, cid, recs); err != nil {
		return nil, err
	}
	err = clean(db).Transaction(func(tx *gorm.DB) error {
		if err := clean(tx).Create(&env).Error; err != nil {
			return err
		}
		if err := clean(tx).Create(&recs).Error; err != nil {
			return err
		}
		if len(fields) > 0 {
			if err := clean(tx).Create(&fields).Error; err != nil {
				return err
			}
		}
		return s.event(tx, &env, nil, a.actor(), EvCreated, map[string]interface{}{"recipients": len(recs), "fields": len(fields)})
	})
	if err != nil {
		return nil, err
	}
	return &env, nil
}

// UpdateDraft replaces a draft's settings, people and fields.
func (s *Service) UpdateDraft(db *gorm.DB, a Sender, id uuid.UUID, in EnvelopeInput) error {
	cur, err := s.Open(db, a, id)
	if err != nil {
		return err
	}
	in.DocumentID = cur.DocumentID
	if in.ContractID == nil {
		in.ContractID = cur.ContractID
	}
	env, recs, fields, err := normalize(db, a, &in, s.Keys)
	if err != nil {
		return err
	}
	if env.Title == "" {
		env.Title = cur.Title
	}
	if err := checkContractSigners(db, a.TenantID, cur.ContractID, recs); err != nil {
		return err
	}
	return clean(db).Transaction(func(tx *gorm.DB) error {
		locked, err := lockEnvelope(tx, a.TenantID, id)
		if err != nil {
			return err
		}
		if locked.Status != StatusDraft {
			return conflict("this request was already sent")
		}
		for i := range recs {
			recs[i].EnvelopeID = id
		}
		for i := range fields {
			fields[i].EnvelopeID = id
		}
		if err := clean(tx).Where("envelope_id = ?", id).Delete(&models.ESignField{}).Error; err != nil {
			return err
		}
		if err := clean(tx).Unscoped().Where("envelope_id = ?", id).Delete(&models.ESignRecipient{}).Error; err != nil {
			return err
		}
		if err := clean(tx).Create(&recs).Error; err != nil {
			return err
		}
		if len(fields) > 0 {
			if err := clean(tx).Create(&fields).Error; err != nil {
				return err
			}
		}
		return clean(tx).Model(&models.ESignEnvelope{}).Where("id = ?", id).Updates(map[string]interface{}{
			"title": env.Title, "message": env.Message, "signing_order": env.SigningOrder, "verify_method": env.VerifyMethod,
			"expiry_days": env.ExpiryDays, "warn_days": env.WarnDays, "remind_every": env.RemindEvery, "updated_at": s.Now(),
		}).Error
	})
}

// DeleteDraft removes a draft that was never sent.
func (s *Service) DeleteDraft(db *gorm.DB, a Sender, id uuid.UUID) error {
	if _, err := s.Open(db, a, id); err != nil {
		return err
	}
	return clean(db).Transaction(func(tx *gorm.DB) error {
		env, err := lockEnvelope(tx, a.TenantID, id)
		if err != nil {
			return err
		}
		if env.Status != StatusDraft {
			return conflict("only a draft can be deleted; cancel a sent request instead")
		}
		return clean(tx).Delete(&models.ESignEnvelope{}, "id = ?", id).Error
	})
}

// Send fixes the file that is being signed and notifies the first people.
func (s *Service) Send(db *gorm.DB, a Sender, id uuid.UUID) error {
	cur, err := s.Open(db, a, id)
	if err != nil {
		return err
	}
	doc, err := loadDocument(db, a, cur.DocumentID)
	if err != nil {
		return invalid("the document was not found")
	}
	if doc.Status == "deleted" || doc.Status == "archived" {
		return conflict("the document is %s", doc.Status)
	}
	if !isPDFName(doc) {
		return invalid(NotPDF)
	}
	if !s.Keys.CanSeal() {
		return conflict("signing is not set up on this server yet (no seal key is configured). Ask your administrator")
	}
	data, err := s.Files.Read(a.TenantID, doc.FilePath)
	if err != nil {
		return ErrUnavailable
	}
	if !bytes.HasPrefix(bytes.TrimLeft(data[:min(len(data), 1024)], "\x00\t\r\n "), []byte("%PDF")) {
		return invalid(NotPDF)
	}
	pages, err := PageCount(data)
	if err != nil || pages < 1 {
		return invalid("the PDF could not be read; it may be damaged or password protected")
	}
	hash := SHA256Hex(data)
	// pin the version row too, when the document has one for its current version
	var versionID *uuid.UUID
	var ver models.DocumentVersion
	if err := clean(db).Where("tenant_id = ? AND document_id = ? AND version_number = ?", a.TenantID, doc.ID, doc.Version).
		Order("created_at DESC").Limit(1).Find(&ver).Error; err == nil && ver.ID != uuid.Nil && (ver.FileHash == "" || ver.FileHash == hash) {
		vid := ver.ID
		versionID = &vid
	}
	var o outbox
	err = clean(db).Transaction(func(tx *gorm.DB) error {
		env, err := lockEnvelope(tx, a.TenantID, id)
		if err != nil {
			return err
		}
		if env.Status != StatusDraft {
			return conflict("this request was already sent")
		}
		var busy int64
		clean(tx).Model(&models.ESignEnvelope{}).Where("tenant_id = ? AND document_id = ? AND id <> ? AND status IN ?", a.TenantID, env.DocumentID, env.ID, ActiveStatuses).Count(&busy)
		if busy > 0 {
			return conflict("this document is already out for signature. Cancel that request first")
		}
		recs, err := loadRecipients(tx, env.ID)
		if err != nil {
			return err
		}
		fields, err := loadFields(tx, env.ID)
		if err != nil {
			return err
		}
		if err := checkReady(recs, fields, pages); err != nil {
			return err
		}
		now := s.Now()
		exp := now.Add(time.Duration(env.ExpiryDays) * 24 * time.Hour)
		upd := map[string]interface{}{
			"status": StatusSent, "sent_at": now, "expires_at": exp, "original_version_id": versionID, "original_version": doc.Version, "original_path": doc.FilePath,
			"original_hash": hash, "original_pages": pages, "updated_at": now,
		}
		if err := clean(tx).Model(&models.ESignEnvelope{}).Where("id = ?", env.ID).Updates(upd).Error; err != nil {
			return err
		}
		env.Status, env.SentAt, env.ExpiresAt, env.OriginalVersionID, env.OriginalVersion, env.OriginalPath, env.OriginalHash, env.OriginalPages =
			StatusSent, &now, &exp, versionID, doc.Version, doc.FilePath, hash, pages
		if err := s.event(tx, env, nil, a.actor(), EvSent, map[string]interface{}{
			"recipients": len(recs), "fields": len(fields), "signing_order": env.SigningOrder, "verify_method": env.VerifyMethod,
			"expires_at": exp, "document_version": doc.Version, "document_version_id": versionID, "purpose": Purpose, "privacy_version": PrivacyVersion,
		}); err != nil {
			return err
		}
		// viewers can look from the start and never hold up the queue; CCs hear nothing until the sealed copy
		org := orgName(tx, a.TenantID)
		for i := range recs {
			if recs[i].Role == RoleViewer {
				if err := s.notify(tx, env, &recs[i], &o, org); err != nil {
					return err
				}
			}
		}
		return s.advance(tx, env, &o)
	})
	if err != nil {
		return err
	}
	s.flush(&o)
	return nil
}

// notify issues the recipient's link and emails it.
func (s *Service) notify(tx *gorm.DB, env *models.ESignEnvelope, r *models.ESignRecipient, o *outbox, org string) error {
	now := s.Now()
	version := r.TokenVersion + 1
	token := s.Keys.LinkToken(r.ID, version)
	if err := clean(tx).Model(&models.ESignRecipient{}).Where("id = ?", r.ID).Updates(map[string]interface{}{
		"status": RSent, "notified_at": now, "token_hash": HashToken(token), "token_version": version, "token_issued_at": now,
	}).Error; err != nil {
		return err
	}
	r.Status, r.NotifiedAt, r.TokenHash, r.TokenVersion, r.TokenIssuedAt = RSent, &now, HashToken(token), version, &now
	o.add(inviteMail(s, env, r, org, s.link(token)))
	return s.event(tx, env, r, system(), EvLinkEmailed, map[string]interface{}{"role": r.Role, "to": r.Email})
}

// advance notifies whoever is next. Only signers and approvers form the queue.
func (s *Service) advance(tx *gorm.DB, env *models.ESignEnvelope, o *outbox) error {
	if !open(env) {
		return nil
	}
	recs, err := loadRecipients(tx, env.ID)
	if err != nil {
		return err
	}
	next := 0
	for _, r := range recs {
		if acts(r.Role) && !done(r.Status) && (next == 0 || r.Order < next) {
			next = r.Order
		}
	}
	if next == 0 {
		return nil // everyone has acted: the caller seals
	}
	org := ""
	for i := range recs {
		r := &recs[i]
		if !acts(r.Role) || r.Status != RWaiting {
			continue
		}
		if env.SigningOrder == OrderSequential && r.Order != next {
			continue
		}
		if org == "" {
			org = orgName(tx, env.TenantID)
		}
		if err := s.notify(tx, env, r, o, org); err != nil {
			return err
		}
	}
	return nil
}

// allActed reports whether every signer and approver has signed or approved.
func allActed(recs []models.ESignRecipient) bool {
	n := 0
	for _, r := range recs {
		if !acts(r.Role) {
			continue
		}
		n++
		if r.Status != RSigned && r.Status != RApproved {
			return false
		}
	}
	return n > 0
}

// refreshStatus sets the envelope status that follows from its recipients.
func (s *Service) refreshStatus(tx *gorm.DB, env *models.ESignEnvelope) error {
	if !open(env) {
		return nil
	}
	recs, err := loadRecipients(tx, env.ID)
	if err != nil {
		return err
	}
	st := StatusSent
	for _, r := range recs {
		if r.Status == RSigned || r.Status == RApproved {
			st = StatusPartiallySigned
			break
		}
		if r.Status == RViewed {
			st = StatusViewed
		}
	}
	if st == env.Status {
		return nil
	}
	env.Status = st
	return clean(tx).Model(&models.ESignEnvelope{}).Where("id = ?", env.ID).Updates(map[string]interface{}{"status": st, "updated_at": s.Now()}).Error
}

// Open loads an envelope whose document the sender may open.
func (s *Service) Open(db *gorm.DB, a Sender, id uuid.UUID) (*models.ESignEnvelope, error) {
	var env models.ESignEnvelope
	if err := clean(db).Where("tenant_id = ? AND id = ?", a.TenantID, id).First(&env).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if _, err := loadDocument(db, a, env.DocumentID); err != nil {
		return nil, ErrNotFound
	}
	return &env, nil
}

// checkContractSigners makes sure a recipient only names a signer of the envelope's own contract.
func checkContractSigners(db *gorm.DB, tenantID string, contractID *uuid.UUID, recs []models.ESignRecipient) error {
	for _, r := range recs {
		if r.ContractSignerID == nil {
			continue
		}
		if contractID == nil {
			return invalid("a contract signer was given, but the document is not a contract")
		}
		var n int64
		clean(db).Model(&models.ContractSigner{}).Where("tenant_id = ? AND contract_id = ? AND id = ?", tenantID, *contractID, *r.ContractSignerID).Count(&n)
		if n == 0 {
			return invalid("a contract signer was not found on this contract")
		}
	}
	return nil
}

// Restart cancels a request (when it is still out) and saves a new draft with
// the same people, fields and settings, for sending the document again, for
// example after a new version was uploaded.
func (s *Service) Restart(db *gorm.DB, a Sender, id uuid.UUID) (*models.ESignEnvelope, error) {
	cur, err := s.Open(db, a, id)
	if err != nil {
		return nil, err
	}
	if cur.Status == StatusDraft || cur.Status == StatusCompleted {
		return nil, conflict("only a request that was sent and not completed can be restarted")
	}
	if open(cur) {
		if err := s.Cancel(db, a, id, "Replaced by a new request"); err != nil {
			return nil, err
		}
	}
	recs, err := loadRecipients(db, id)
	if err != nil {
		return nil, err
	}
	fields, err := loadFields(db, id)
	if err != nil {
		return nil, err
	}
	warn, remind := cur.WarnDays, cur.RemindEvery
	in := EnvelopeInput{
		DocumentID: cur.DocumentID, ContractID: cur.ContractID, Title: cur.Title, Message: cur.Message, SigningOrder: cur.SigningOrder,
		VerifyMethod: cur.VerifyMethod, ExpiryDays: cur.ExpiryDays, WarnDays: &warn, RemindEvery: &remind,
	}
	if in.VerifyMethod == VerifyAccessCode {
		in.VerifyMethod = VerifyEmailCode // access codes are stored hashed and cannot be copied; the sender sets new ones
	}
	for _, r := range recs {
		in.Recipients = append(in.Recipients, RecipientInput{Key: r.ID.String(), Name: r.Name, Email: r.Email, Role: r.Role, Order: r.Order,
			UserID: r.UserID, ContactID: r.ContactID, ContractSignerID: r.ContractSignerID})
	}
	for _, f := range fields {
		req := f.Required
		in.Fields = append(in.Fields, FieldInput{RecipientKey: f.RecipientID.String(), Type: f.Type, Page: f.Page, X: f.X, Y: f.Y, W: f.W, H: f.H, Required: &req, Label: f.Label})
	}
	return s.CreateDraft(db, a, in)
}
