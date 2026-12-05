package esign

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"backend/models"

	"github.com/google/uuid"
	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
	"gorm.io/gorm"
)

// stamps builds the drawings for filled fields; only one recipient's when only is set.
func (s *Service) stamps(db *gorm.DB, envID uuid.UUID, only *uuid.UUID) ([]Stamp, error) {
	recs, err := loadRecipients(db, envID)
	if err != nil {
		return nil, err
	}
	fields, err := loadFields(db, envID)
	if err != nil {
		return nil, err
	}
	byID := map[uuid.UUID]models.ESignRecipient{}
	for _, r := range recs {
		byID[r.ID] = r
	}
	var out []Stamp
	for _, f := range fields {
		if only != nil && f.RecipientID != *only {
			continue
		}
		r, ok := byID[f.RecipientID]
		if !ok || r.Status != RSigned || f.Value == "" {
			continue
		}
		st := Stamp{Page: f.Page, X: f.X, Y: f.Y, W: f.W, H: f.H}
		switch f.Type {
		case FieldSignature, FieldInitials:
			src := r.SignatureImage
			if f.Type == FieldInitials {
				src = r.InitialsImage
			}
			img, err := DecodePNGDataURL(src)
			if err != nil {
				return nil, fmt.Errorf("signature image of recipient %s: %w", r.ID, err)
			}
			st.Image = img
		default:
			st.Text = f.Value
		}
		out = append(out, st)
	}
	return out, nil
}

// StampPDF draws stamps on a PDF without sealing it (a signer's own copy).
func StampPDF(original []byte, stamps []Stamp) ([]byte, error) {
	if len(stamps) == 0 {
		return original, nil
	}
	dims, err := api.PageDims(bytes.NewReader(original), pdfConf())
	if err != nil {
		return nil, err
	}
	overlay, err := buildOverlay(dims, stamps)
	if err != nil {
		return nil, err
	}
	wm, err := api.PDFMultiWatermarkForReadSeeker(bytes.NewReader(overlay), 1, 1, "position:c, scalefactor:1 abs, rotation:0, opacity:1", true, false, types.POINTS)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := api.AddWatermarks(bytes.NewReader(original), &out, nil, wm, pdfConf()); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// AuditExport is the downloadable audit trail.
type AuditExport struct {
	EnvelopeID    uuid.UUID           `json:"envelope_id"`
	DocumentID    uuid.UUID           `json:"document_id"`
	Title         string              `json:"title"`
	Organisation  string              `json:"organisation"`
	Sender        string              `json:"sender"`
	Status        string              `json:"status"`
	SigningOrder  string              `json:"signing_order"`
	VerifyMethod  string              `json:"verify_method"`
	OriginalHash  string              `json:"original_sha256"`
	FinalHash     string              `json:"final_sha256,omitempty"`
	Seal          string              `json:"seal_hmac,omitempty"`
	Purpose       string              `json:"processing_purpose"`
	Agreed        []AgreedText        `json:"agreed_texts"`
	ChainVerified bool                `json:"chain_verified"`
	Recipients    []auditRecipient    `json:"recipients"`
	Events        []models.ESignEvent `json:"events"`
	ExportedAt    time.Time           `json:"exported_at"`
}

type auditRecipient struct {
	ID          uuid.UUID  `json:"id"`
	Name        string     `json:"name"`
	Email       string     `json:"email"`
	Role        string     `json:"role"`
	Order       int        `json:"order"`
	Status      string     `json:"status"`
	VerifiedBy  string     `json:"verified_by"`
	ViewedAt    *time.Time `json:"viewed_at"`
	CompletedAt *time.Time `json:"completed_at"`
	IP          string     `json:"ip"`
	Device      string     `json:"device"`
	Reason      string     `json:"decline_reason,omitempty"`
}

func (s *Service) auditExport(db *gorm.DB, env *models.ESignEnvelope) (*AuditExport, error) {
	recs, err := loadRecipients(db, env.ID)
	if err != nil {
		return nil, err
	}
	events, err := loadEvents(db, env.ID)
	if err != nil {
		return nil, err
	}
	out := &AuditExport{
		EnvelopeID: env.ID, DocumentID: env.DocumentID, Title: env.Title, Organisation: orgName(db, env.TenantID), Sender: env.SenderName,
		Status: env.Status, SigningOrder: env.SigningOrder, VerifyMethod: env.VerifyMethod, OriginalHash: env.OriginalHash,
		FinalHash: env.FinalHash, Seal: env.Seal, Purpose: Purpose, ChainVerified: VerifyChain(events), Events: events, ExportedAt: s.Now(),
		Agreed: agreedTexts(events),
	}
	for _, r := range recs {
		out.Recipients = append(out.Recipients, auditRecipient{
			ID: r.ID, Name: r.Name, Email: r.Email, Role: r.Role, Order: r.Order, Status: r.Status, VerifiedBy: r.VerifiedBy,
			ViewedAt: r.ViewedAt, CompletedAt: r.CompletedAt, IP: r.SignIP, Device: r.SignDevice, Reason: r.DeclineReason,
		})
	}
	return out, nil
}

// AgreedText is a consent statement or privacy notice someone accepted.
type AgreedText struct {
	Kind    string `json:"kind"` // CONSENT | PRIVACY
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
	Text    string `json:"text"`
}

// agreedTexts lists the distinct texts recorded on signatures and approvals.
func agreedTexts(events []models.ESignEvent) []AgreedText {
	known := map[string]string{ConsentVersion: ConsentText, PrivacyVersion: PrivacyText}
	seen := map[string]bool{}
	out := []AgreedText{}
	for _, e := range events {
		if e.Event != EvSigned && e.Event != EvApproved {
			continue
		}
		var d map[string]interface{}
		if json.Unmarshal([]byte(e.Details), &d) != nil {
			continue
		}
		for _, k := range []struct{ kind, v, h string }{{"CONSENT", "consent_version", "consent_sha256"}, {"PRIVACY", "privacy_version", "privacy_sha256"}} {
			v, _ := d[k.v].(string)
			h, _ := d[k.h].(string)
			if v == "" || seen[v] {
				continue
			}
			seen[v] = true
			out = append(out, AgreedText{Kind: k.kind, Version: v, SHA256: h, Text: known[v]})
		}
	}
	return out
}

var roleWord = map[string]string{RoleSigner: "Signer", RoleApprover: "Approver", RoleViewer: "Viewer", RoleCC: "CC"}
var statusWord = map[string]string{
	RWaiting: "Waiting", RSent: "Sent", REmailFailed: "Email failed", RViewed: "Viewed", RSigned: "Signed", RApproved: "Approved",
	RDeclined: "Declined", RRejected: "Rejected", RCopied: "Copied",
}

func (s *Service) certificate(a *AuditExport, completed time.Time) Certificate {
	c := Certificate{EnvelopeID: a.EnvelopeID.String(), Title: a.Title, Sender: a.Sender, Organisation: a.Organisation, OriginalHash: a.OriginalHash,
		Completed: completed, VerifyURL: s.VerifyURL(), Agreed: a.Agreed}
	for _, r := range a.Recipients {
		c.Signers = append(c.Signers, CertSigner{Name: r.Name, Email: r.Email, Role: roleWord[r.Role], Status: statusWord[r.Status], Method: r.VerifiedBy, IP: r.IP, At: r.CompletedAt})
	}
	names := map[uuid.UUID]string{}
	for _, r := range a.Recipients {
		names[r.ID] = r.Name
	}
	for _, e := range a.Events {
		who := e.ActorName
		if e.ActorEmail != "" {
			who += " <" + e.ActorEmail + ">"
		}
		if e.ActorKind != "RECIPIENT" && e.RecipientID != nil && names[*e.RecipientID] != "" {
			who += " (for " + names[*e.RecipientID] + ")"
		}
		c.Events = append(c.Events, CertRow{When: e.CreatedAt, Event: e.Event, Who: who, IP: e.IP, Device: e.Device, Method: e.VerifyMethod, Hash: e.DocumentHash})
	}
	return c
}

// Complete finishes an envelope once everyone has acted. It is the body of the
// esign.complete task, keyed by envelope id, and every step is idempotent and
// recorded on the envelope, so a retry after a crash skips what is done:
//
//  1. seal the pinned original, store it as a new document version (status Completed)
//  2. record the signing on the contract, and link recipients to contract signers
//  3. email the sealed copy to signers, approvers and CCs
func (s *Service) Complete(db *gorm.DB, tenantID string, id uuid.UUID) error {
	var env models.ESignEnvelope
	if err := clean(db).Where("tenant_id = ? AND id = ?", tenantID, id).First(&env).Error; err != nil {
		return err
	}
	if env.CompletedAt == nil {
		return nil // not everyone has acted
	}
	if env.Status != StatusCompleted {
		if !isActive(env.Status) {
			return nil
		}
		if err := s.seal(db, &env); err != nil {
			return err
		}
	}
	if env.ContractID != nil && env.ContractDoneAt == nil {
		if err := s.recordContract(db, &env); err != nil {
			return err
		}
	}
	if env.CopiesSentAt == nil {
		if err := s.sendCopies(db, &env); err != nil {
			return err
		}
	}
	return nil
}

// sealedPath is fixed per envelope, so a retried seal overwrites its own file.
func sealedPath(id uuid.UUID) string { return "esign/" + id.String() + "/signed.pdf" }

func (s *Service) seal(db *gorm.DB, env *models.ESignEnvelope) error {
	id, tenantID := env.ID, env.TenantID
	fail := func(reason string, err error) error {
		log.Printf("esign: sealing %s failed: %s: %v", id, reason, err)
		clean(db).Model(&models.ESignEnvelope{}).Where("id = ?", id).Updates(map[string]interface{}{"seal_error": reason, "seal_attempts": gorm.Expr("seal_attempts + 1")})
		return fmt.Errorf("sealing: %s", reason)
	}
	if !s.Keys.CanSeal() {
		return fail("NO_SEAL_KEY", nil)
	}
	recs, err := loadRecipients(db, id)
	if err != nil {
		return err
	}
	if !allActed(recs) {
		return nil
	}
	orig, err := s.Files.Read(tenantID, env.OriginalPath)
	if err != nil {
		return fail("FILE_UNAVAILABLE", err)
	}
	if SHA256Hex(orig) != env.OriginalHash {
		return fail("FILE_CHANGED", nil) // only the pinned bytes are ever sealed
	}
	stamps, err := s.stamps(db, id, nil)
	if err != nil {
		return fail("STAMPS", err)
	}
	sealedAt := s.Now()
	// the trail in the file ends with the completion entry, then the file is sealed
	audit, err := s.auditExport(db, env)
	if err != nil {
		return fail("AUDIT", err)
	}
	audit.Status = StatusCompleted
	audit.Events = append(audit.Events, models.ESignEvent{Event: EvCompleted, ActorKind: "SYSTEM", ActorName: "360IQ", CreatedAt: sealedAt, DocumentHash: env.OriginalHash})
	aj, _ := json.MarshalIndent(audit, "", "  ")
	final, err := SealPDF(orig, stamps, s.certificate(audit, sealedAt), aj)
	if err != nil {
		return fail("PDF", err)
	}
	hash := SHA256Hex(final)
	path := sealedPath(id)
	if err := s.Files.Write(tenantID, path, final, "application/pdf"); err != nil {
		return fail("STORE", err)
	}
	mac, keyID := s.Keys.Seal(id.String(), hash)
	return clean(db).Transaction(func(tx *gorm.DB) error {
		locked, err := lockEnvelope(tx, tenantID, id)
		if err != nil {
			return err
		}
		if locked.Status == StatusCompleted || !isActive(locked.Status) {
			*env = *locked
			return nil // sealed by another run meanwhile
		}
		var doc models.Document
		if err := clean(tx).Where("tenant_id = ? AND id = ?", tenantID, locked.DocumentID).First(&doc).Error; err != nil {
			return err
		}
		v := models.DocumentVersion{
			TenantBaseModel: models.TenantBaseModel{TenantID: tenantID},
			FilePath:        path, FileName: strings.TrimSuffix(doc.FileName, ".pdf") + " (signed).pdf", FileSize: int64(len(final)), FileHash: hash,
			ChangeNotes: fmt.Sprintf("Signed by everyone through 360IQ e-signature (request %s), from version %d. Sealed SHA-256 %s; original SHA-256 %s.",
				id, locked.OriginalVersion, hash, locked.OriginalHash),
			UploadedByID: locked.SenderID, IsEncrypted: doc.IsEncrypted,
		}
		if err := s.Versions.CreateVersion(clean(tx), doc.ID, &v); err != nil {
			return err
		}
		if err := clean(tx).Model(&models.Document{}).Where("id = ?", doc.ID).Update("status", "signed").Error; err != nil {
			return err
		}
		if err := clean(tx).Model(&models.ESignEnvelope{}).Where("id = ?", id).Updates(map[string]interface{}{
			"status": StatusCompleted, "sealed_at": sealedAt, "final_version": v.VersionNumber, "final_path": path, "final_hash": hash,
			"seal": mac, "seal_key_id": keyID, "seal_error": "", "purge_after": sealedAt.Add(s.KeepCompleted), "updated_at": sealedAt,
		}).Error; err != nil {
			return err
		}
		locked.Status, locked.FinalHash, locked.FinalPath, locked.FinalVersion, locked.SealedAt, locked.Seal, locked.SealKeyID =
			StatusCompleted, hash, path, v.VersionNumber, &sealedAt, mac, keyID
		if err := s.event(tx, locked, nil, system(), EvCompleted, map[string]interface{}{
			"original_sha256": locked.OriginalHash, "final_sha256": hash, "document_version": v.VersionNumber, "seal_hmac": mac, "seal_key_id": keyID,
		}); err != nil {
			return err
		}
		// signature images are in the sealed file now; the database copies are not needed
		if err := clean(tx).Model(&models.ESignRecipient{}).Where("envelope_id = ?", id).Updates(map[string]interface{}{
			"signature_image": "", "initials_image": "",
		}).Error; err != nil {
			return err
		}
		if err := s.notifySender(tx, locked, nil, "COMPLETED", "Everyone has signed "+locked.Title+". The sealed copy is saved as version "+fmt.Sprint(v.VersionNumber)+".", false); err != nil {
			return err
		}
		*env = *locked
		return nil
	})
}

// recordContract marks the contract signed (through ContractIQ) and links each
// recipient to the contract signer it stands for.
func (s *Service) recordContract(db *gorm.DB, env *models.ESignEnvelope) error {
	if s.Contracts != nil && env.SealedAt != nil {
		if err := s.Contracts.RecordSigned(db, env.TenantID, *env.ContractID, *env.SealedAt, env.SenderID, env.FinalVersion, env.FinalHash); err != nil {
			return fmt.Errorf("recording the signing on the contract: %w", err)
		}
	}
	return clean(db).Transaction(func(tx *gorm.DB) error {
		locked, err := lockEnvelope(tx, env.TenantID, env.ID)
		if err != nil {
			return err
		}
		if locked.ContractDoneAt != nil {
			return nil
		}
		type signer struct {
			ID        uuid.UUID
			ContactID uuid.UUID
			Email     string
		}
		var signers []signer
		clean(tx).Table("contract_signers").Select("contract_signers.id, contract_signers.contact_id, contacts.email").
			Joins("LEFT JOIN contacts ON contacts.id = contract_signers.contact_id").
			Where("contract_signers.tenant_id = ? AND contract_signers.contract_id = ? AND contract_signers.deleted_at IS NULL", env.TenantID, *env.ContractID).
			Scan(&signers)
		recs, err := loadRecipients(tx, env.ID)
		if err != nil {
			return err
		}
		linked := 0
		for _, r := range recs {
			if r.ContractSignerID != nil || !acts(r.Role) {
				continue
			}
			for _, cs := range signers {
				if (r.ContactID != nil && *r.ContactID == cs.ContactID) || (cs.Email != "" && strings.EqualFold(cs.Email, r.Email)) {
					id := cs.ID
					if err := clean(tx).Model(&models.ESignRecipient{}).Where("id = ?", r.ID).Update("contract_signer_id", &id).Error; err != nil {
						return err
					}
					linked++
					break
				}
			}
		}
		now := s.Now()
		if err := clean(tx).Model(&models.ESignEnvelope{}).Where("id = ?", env.ID).Update("contract_done_at", now).Error; err != nil {
			return err
		}
		env.ContractDoneAt = &now
		return s.event(tx, locked, nil, system(), EvContract, map[string]interface{}{"contract_id": env.ContractID, "signers_linked": linked})
	})
}

// sendCopies emails the sealed copy. The step is marked done before the mails
// go out, so a retry never sends twice; a mail that fails is logged and in the trail.
func (s *Service) sendCopies(db *gorm.DB, env *models.ESignEnvelope) error {
	final, err := s.readPinned(env)
	if err != nil {
		return err
	}
	var o outbox
	err = clean(db).Transaction(func(tx *gorm.DB) error {
		locked, err := lockEnvelope(tx, env.TenantID, env.ID)
		if err != nil {
			return err
		}
		if locked.CopiesSentAt != nil {
			return nil
		}
		recs, err := loadRecipients(tx, env.ID)
		if err != nil {
			return err
		}
		now := s.Now()
		org := orgName(tx, env.TenantID)
		name := safeFileName(locked.Title) + " (signed).pdf"
		for i := range recs {
			r := &recs[i]
			if r.Role == RoleViewer {
				continue
			}
			var atts []Attachment
			if len(final) <= s.MaxAttachment {
				atts = []Attachment{{Name: name, ContentType: "application/pdf", Data: final}}
			}
			link := ""
			if r.Role != RoleCC && len(atts) == 0 {
				link = s.link(s.Keys.LinkToken(r.ID, r.TokenVersion))
			}
			o.add(completedMail(s, locked, r, org, atts, link))
			if r.Role == RoleCC {
				if err := clean(tx).Model(&models.ESignRecipient{}).Where("id = ?", r.ID).Updates(map[string]interface{}{"status": RCopied, "completed_at": now}).Error; err != nil {
					return err
				}
			}
			if err := s.event(tx, locked, r, system(), EvCopyEmailed, map[string]interface{}{"to": r.Email, "attached": len(atts) > 0}); err != nil {
				return err
			}
		}
		if err := clean(tx).Model(&models.ESignEnvelope{}).Where("id = ?", env.ID).Update("copies_sent_at", now).Error; err != nil {
			return err
		}
		env.CopiesSentAt = &now
		var u models.User
		if clean(tx).Where("id = ?", locked.SenderID).First(&u).Error == nil && u.Email != "" {
			o.add(senderMail(s, locked, u, "COMPLETED", "Everyone has signed "+locked.Title+". The sealed copy is saved as a new version of the document."))
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.flush(&o)
	return nil
}

// ---- sender actions ----

// Remind emails the link again to people who have not acted yet; all of them, or one.
func (s *Service) Remind(db *gorm.DB, a Sender, id uuid.UUID, only *uuid.UUID) (int, error) {
	if _, err := s.Open(db, a, id); err != nil {
		return 0, err
	}
	var o outbox
	n := 0
	err := clean(db).Transaction(func(tx *gorm.DB) error {
		env, err := lockEnvelope(tx, a.TenantID, id)
		if err != nil {
			return err
		}
		if !open(env) {
			return conflict("this request is no longer open")
		}
		recs, err := loadRecipients(tx, id)
		if err != nil {
			return err
		}
		org := orgName(tx, a.TenantID)
		now := s.Now()
		for i := range recs {
			r := &recs[i]
			if only != nil && r.ID != *only {
				continue
			}
			if !acts(r.Role) || (r.Status != RSent && r.Status != RViewed) { // an address that failed needs a resend, not a reminder
				continue
			}
			if r.LastRemindedAt != nil && now.Sub(*r.LastRemindedAt) < s.ManualRemindGap {
				if only != nil {
					return conflict("%s was reminded a few minutes ago", r.Name)
				}
				continue
			}
			if err := s.remind(tx, env, r, &o, org, s.actorFor(a), false); err != nil {
				return err
			}
			n++
		}
		if n == 0 && only != nil {
			return conflict("this person has nothing left to do")
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	s.flush(&o)
	return n, nil
}

func (s *Service) actorFor(a Sender) Actor { return a.actor() }

func (s *Service) remind(tx *gorm.DB, env *models.ESignEnvelope, r *models.ESignRecipient, o *outbox, org string, who Actor, warning bool) error {
	now := s.Now()
	if err := clean(tx).Model(&models.ESignRecipient{}).Where("id = ?", r.ID).Updates(map[string]interface{}{
		"last_reminded_at": now, "reminders": gorm.Expr("reminders + 1"),
	}).Error; err != nil {
		return err
	}
	o.add(reminderMail(s, env, r, org, s.link(s.Keys.LinkToken(r.ID, r.TokenVersion)), warning))
	return s.event(tx, env, r, who, EvReminded, map[string]interface{}{"expiry_warning": warning})
}

// Resend gives a recipient a new link; the old one stops working.
func (s *Service) Resend(db *gorm.DB, a Sender, id, rid uuid.UUID) error {
	if _, err := s.Open(db, a, id); err != nil {
		return err
	}
	var o outbox
	err := clean(db).Transaction(func(tx *gorm.DB) error {
		env, err := lockEnvelope(tx, a.TenantID, id)
		if err != nil {
			return err
		}
		if !open(env) {
			return conflict("this request is no longer open")
		}
		var r models.ESignRecipient
		if err := clean(tx).Where("envelope_id = ? AND id = ?", id, rid).First(&r).Error; err != nil {
			return ErrNotFound
		}
		if r.Role == RoleCC || !pending(r.Status) {
			return conflict("a new link can only be sent to someone who has a link and has not responded")
		}
		if err := clearAccess(tx, r.ID); err != nil {
			return err
		}
		if err := s.event(tx, env, &r, a.actor(), EvResent, map[string]interface{}{"to": r.Email}); err != nil {
			return err
		}
		if err := s.notify(tx, env, &r, &o, orgName(tx, a.TenantID)); err != nil {
			return err
		}
		return s.refreshStatus(tx, env)
	})
	if err != nil {
		return err
	}
	s.flush(&o)
	return nil
}

// clearAccess ends a recipient's session and codes (before a new link).
func clearAccess(tx *gorm.DB, rid uuid.UUID) error {
	return clean(tx).Model(&models.ESignRecipient{}).Where("id = ?", rid).Updates(map[string]interface{}{
		"session_hash": "", "session_expires_at": nil, "code_hash": "", "code_expires_at": nil, "code_tries": 0, "code_failures": 0, "locked_until": nil,
	}).Error
}

// Replace changes the email (and name) of someone who has not responded yet.
func (s *Service) Replace(db *gorm.DB, a Sender, id, rid uuid.UUID, email, name string) error {
	if _, err := s.Open(db, a, id); err != nil {
		return err
	}
	email, err := CleanEmail(email)
	if err != nil {
		return err
	}
	name = squash(name)
	if len([]rune(name)) > 120 {
		return invalid("the name is longer than 120 characters")
	}
	var o outbox
	err = clean(db).Transaction(func(tx *gorm.DB) error {
		env, err := lockEnvelope(tx, a.TenantID, id)
		if err != nil {
			return err
		}
		if !open(env) && env.Status != StatusDraft {
			return conflict("this request is no longer open")
		}
		var r models.ESignRecipient
		if err := clean(tx).Where("envelope_id = ? AND id = ?", id, rid).First(&r).Error; err != nil {
			return ErrNotFound
		}
		if done(r.Status) || r.Status == RCopied {
			return conflict("%s has already responded", r.Name)
		}
		if strings.EqualFold(r.Email, email) && (name == "" || name == r.Name) {
			return invalid("that is the same address")
		}
		old := r.Email
		upd := map[string]interface{}{"email": email, "contact_id": nil, "user_id": nil}
		if name != "" {
			upd["name"] = name
			r.Name = name
		}
		if err := clean(tx).Model(&models.ESignRecipient{}).Where("id = ?", r.ID).Updates(upd).Error; err != nil {
			return err
		}
		r.Email = email
		if err := clearAccess(tx, r.ID); err != nil {
			return err
		}
		if err := s.event(tx, env, &r, a.actor(), EvEmailReplaced, map[string]interface{}{"from": old, "to": email}); err != nil {
			return err
		}
		if env.Status == StatusDraft || r.Status == RWaiting || r.Role == RoleCC {
			return nil // emailed when their turn comes; a CC only gets the sealed copy
		}
		if err := clean(tx).Model(&models.ESignRecipient{}).Where("id = ?", r.ID).Updates(map[string]interface{}{"viewed_at": nil, "status": RSent}).Error; err != nil {
			return err
		}
		r.ViewedAt = nil
		if err := s.notify(tx, env, &r, &o, orgName(tx, a.TenantID)); err != nil {
			return err
		}
		return s.refreshStatus(tx, env)
	})
	if err != nil {
		return err
	}
	s.flush(&o)
	return nil
}

// Cancel withdraws a sent request. Links stop working at once.
func (s *Service) Cancel(db *gorm.DB, a Sender, id uuid.UUID, reason string) error {
	if _, err := s.Open(db, a, id); err != nil {
		return err
	}
	reason = clip(strings.TrimSpace(reason), 1000)
	var o outbox
	err := clean(db).Transaction(func(tx *gorm.DB) error {
		env, err := lockEnvelope(tx, a.TenantID, id)
		if err != nil {
			return err
		}
		if !isActive(env.Status) {
			return conflict("only a request that is out for signature can be cancelled")
		}
		if env.CompletedAt != nil {
			return conflict("everyone has already signed; the sealed copy is being made")
		}
		now := s.Now()
		if err := clean(tx).Model(&models.ESignEnvelope{}).Where("id = ?", id).Updates(map[string]interface{}{
			"status": StatusCancelled, "cancelled_at": now, "cancel_reason": reason, "purge_after": now.Add(s.KeepIncomplete), "updated_at": now,
		}).Error; err != nil {
			return err
		}
		env.Status = StatusCancelled
		if err := s.event(tx, env, nil, a.actor(), EvCancelled, map[string]interface{}{"reason": reason}); err != nil {
			return err
		}
		recs, err := loadRecipients(tx, id)
		if err != nil {
			return err
		}
		org := orgName(tx, a.TenantID)
		for i := range recs {
			r := &recs[i]
			if r.Role != RoleCC && pending(r.Status) {
				o.add(closedMail(s, env, r, org, StatusCancelled, reason))
			}
		}
		return clean(tx).Model(&models.ESignRecipient{}).Where("envelope_id = ?", id).Updates(map[string]interface{}{"session_hash": "", "code_hash": ""}).Error
	})
	if err != nil {
		return err
	}
	s.flush(&o)
	return nil
}

// expire ends an envelope whose time ran out. The caller holds the lock.
func (s *Service) expire(tx *gorm.DB, env *models.ESignEnvelope, o *outbox) error {
	if !open(env) || env.ExpiresAt == nil || s.Now().Before(*env.ExpiresAt) {
		return nil
	}
	now := s.Now()
	if err := clean(tx).Model(&models.ESignEnvelope{}).Where("id = ?", env.ID).Updates(map[string]interface{}{
		"status": StatusExpired, "expired_at": now, "purge_after": now.Add(s.KeepIncomplete), "updated_at": now,
	}).Error; err != nil {
		return err
	}
	env.Status, env.ExpiredAt = StatusExpired, &now
	if err := s.event(tx, env, nil, system(), EvExpired, nil); err != nil {
		return err
	}
	recs, err := loadRecipients(tx, env.ID)
	if err != nil {
		return err
	}
	org := orgName(tx, env.TenantID)
	for i := range recs {
		r := &recs[i]
		if r.Role != RoleCC && pending(r.Status) {
			o.add(closedMail(s, env, r, org, StatusExpired, ""))
		}
	}
	return s.notifySender(tx, env, o, "EXPIRED", env.Title+" expired before everyone signed.", true)
}
