package esign

import (
	"bytes"
	"context"
	"image"
	_ "image/png" // decode signature images
	"log"
	"strings"
	"time"

	"backend/models"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Client is where a public request came from.
type Client struct {
	IP     string
	Device string
}

// resolve finds a link token's recipient and envelope. Every failure is the
// same error, so a caller learns nothing about tokens that do not work.
func (s *Service) resolve(db *gorm.DB, token string) (*models.ESignRecipient, *models.ESignEnvelope, error) {
	token = strings.TrimSpace(token)
	if len(token) < 40 || len(token) > 64 {
		return nil, nil, ErrLink
	}
	var r models.ESignRecipient
	if err := clean(db).Where("token_hash = ?", HashToken(token)).First(&r).Error; err != nil {
		return nil, nil, ErrLink
	}
	if r.TokenHash == "" || r.Role == RoleCC {
		return nil, nil, ErrLink
	}
	var env models.ESignEnvelope
	if err := clean(db).Where("tenant_id = ? AND id = ?", r.TenantID, r.EnvelopeID).First(&env).Error; err != nil {
		return nil, nil, ErrLink
	}
	if env.Status == StatusDraft || env.PurgedAt != nil {
		return nil, nil, ErrLink
	}
	return &r, &env, nil
}

func (s *Service) recipientActor(r *models.ESignRecipient, c Client) Actor {
	return Actor{Kind: "RECIPIENT", Name: r.Name, Email: r.Email, IP: c.IP, Device: c.Device, Method: r.VerifiedBy}
}

func closed(status string) bool {
	return status == StatusCancelled || status == StatusExpired || status == StatusDeclined
}

// OpenState is what a signer sees when they open their link, before verifying.
type OpenState struct {
	State         string     `json:"state"` // VERIFY | LOCKED | CLOSED
	ClosedReason  string     `json:"closed_reason,omitempty"`
	Title         string     `json:"title"`
	SenderName    string     `json:"sender_name"`
	Organisation  string     `json:"organisation"`
	RecipientName string     `json:"recipient_name"`
	Role          string     `json:"role"`
	EmailHint     string     `json:"email_hint"`
	VerifyMethod  string     `json:"verify_method"`
	ExpiresAt     *time.Time `json:"expires_at"`
	LockedUntil   *time.Time `json:"locked_until,omitempty"`
	CodeSent      bool       `json:"code_sent"`
	Completed     bool       `json:"completed"`
	PrivacyText   string     `json:"privacy_text"`
}

// expireIfDue ends an envelope whose time ran out, so a link never works past its expiry.
func (s *Service) expireIfDue(db *gorm.DB, env *models.ESignEnvelope) {
	if !open(env) || env.ExpiresAt == nil || s.Now().Before(*env.ExpiresAt) {
		return
	}
	var o outbox
	_ = clean(db).Transaction(func(tx *gorm.DB) error {
		locked, err := lockEnvelope(tx, env.TenantID, env.ID)
		if err != nil {
			return err
		}
		if err := s.expire(tx, locked, &o); err != nil {
			return err
		}
		*env = *locked
		return nil
	})
	s.flush(&o)
}

// OpenLink answers the first request from a link. It changes no status and
// sends nothing: mail scanners open links too. A "link opened" entry goes in
// the trail, at most every five minutes.
func (s *Service) OpenLink(db *gorm.DB, token string, c Client) (*OpenState, error) {
	r, env, err := s.resolve(db, token)
	if err != nil {
		return nil, err
	}
	s.expireIfDue(db, env)
	now := s.Now()
	st := &OpenState{
		State: "VERIFY", Title: env.Title, SenderName: env.SenderName, Organisation: orgName(db, env.TenantID), RecipientName: r.Name, Role: r.Role,
		EmailHint: EmailHint(r.Email), VerifyMethod: env.VerifyMethod, ExpiresAt: env.ExpiresAt, PrivacyText: PrivacyText,
		Completed: env.Status == StatusCompleted,
		CodeSent:  r.CodeHash != "" && r.CodeExpiresAt != nil && now.Before(*r.CodeExpiresAt),
	}
	if closed(env.Status) {
		st.State, st.ClosedReason = "CLOSED", env.Status
		return st, nil
	}
	if r.LockedUntil != nil && now.Before(*r.LockedUntil) {
		st.State, st.LockedUntil = "LOCKED", r.LockedUntil
		return st, nil
	}
	err = clean(db).Transaction(func(tx *gorm.DB) error {
		locked, err := lockEnvelope(tx, env.TenantID, env.ID)
		if err != nil {
			return err
		}
		var recent int64
		clean(tx).Model(&models.ESignEvent{}).Where("envelope_id = ? AND recipient_id = ? AND event = ? AND created_at > ?", env.ID, r.ID, EvOpened, now.Add(-5*time.Minute)).Count(&recent)
		if recent > 0 {
			return nil
		}
		return s.event(tx, locked, r, s.recipientActor(r, c), EvOpened, nil)
	})
	if err != nil {
		return nil, err
	}
	return st, nil
}

// startSession records a passed verification and returns a session token for
// the signing page. Passing verification is what marks a recipient Viewed.
func (s *Service) startSession(tx *gorm.DB, env *models.ESignEnvelope, r *models.ESignRecipient, c Client, method string, o *outbox) (string, error) {
	sess, err := NewSessionToken()
	if err != nil {
		return "", err
	}
	now := s.Now()
	upd := map[string]interface{}{
		"session_hash": HashToken(sess), "session_expires_at": now.Add(s.SessionTTL), "verified_at": now, "verified_by": method,
		"code_hash": "", "code_expires_at": nil, "code_tries": 0, "code_failures": 0, "locked_until": nil,
	}
	first := r.ViewedAt == nil && open(env)
	if first {
		upd["viewed_at"] = now
		if r.Status == RSent || r.Status == REmailFailed {
			upd["status"] = RViewed
		}
	}
	if err := clean(tx).Model(&models.ESignRecipient{}).Where("id = ?", r.ID).Updates(upd).Error; err != nil {
		return "", err
	}
	r.VerifiedBy, r.VerifiedAt = method, &now
	if err := s.event(tx, env, r, s.recipientActor(r, c), EvVerified, map[string]interface{}{"method": method}); err != nil {
		return "", err
	}
	if first {
		if err := s.refreshStatus(tx, env); err != nil {
			return "", err
		}
		if err := s.notifySender(tx, env, o, "VIEWED", r.Name+" opened "+env.Title+".", false); err != nil {
			return "", err
		}
	}
	return sess, nil
}

// SendCode emails a one-time code to the recipient's own address. It is only
// called from an explicit tap on "Send me a code".
func (s *Service) SendCode(db *gorm.DB, token string, c Client) error {
	r, env, err := s.resolve(db, token)
	if err != nil {
		return err
	}
	if env.VerifyMethod != VerifyEmailCode {
		return invalid("this link does not use emailed codes")
	}
	if closed(env.Status) {
		return conflict("this request is closed")
	}
	var o outbox
	err = clean(db).Transaction(func(tx *gorm.DB) error {
		locked, err := lockEnvelope(tx, env.TenantID, env.ID)
		if err != nil {
			return err
		}
		var cur models.ESignRecipient
		if err := clean(tx).Where("id = ?", r.ID).First(&cur).Error; err != nil {
			return err
		}
		now := s.Now()
		if cur.LockedUntil != nil && now.Before(*cur.LockedUntil) {
			return ErrLocked
		}
		window, sent := cur.CodeWindowAt, cur.CodesSent
		if window == nil || now.Sub(*window) > time.Hour {
			window, sent = &now, 0
		}
		if sent >= s.CodesPerHour {
			return tooMany("too many codes were sent. Try again in an hour")
		}
		if cur.CodeExpiresAt != nil && now.Before(*cur.CodeExpiresAt) && now.Sub(cur.CodeExpiresAt.Add(-s.CodeTTL)) < s.CodeGap {
			return tooMany("a code was just sent. Wait a few seconds before asking again")
		}
		code, err := NewOneTimeCode()
		if err != nil {
			return err
		}
		if err := clean(tx).Model(&models.ESignRecipient{}).Where("id = ?", r.ID).Updates(map[string]interface{}{
			"code_hash": s.Keys.CodeHash(r.ID, code), "code_expires_at": now.Add(s.CodeTTL), "code_tries": 0, "codes_sent": sent + 1, "code_window_at": window,
		}).Error; err != nil {
			return err
		}
		o.add(codeMail(s, locked, &cur, code))
		return s.event(tx, locked, &cur, s.recipientActor(&cur, c), EvCodeSent, nil)
	})
	if err != nil {
		return err
	}
	s.flush(&o)
	return nil
}

// Verify checks an emailed code or an access code and starts a session. With
// link-only verification there is no code: the call is the person's tap on
// "Review document".
func (s *Service) Verify(db *gorm.DB, token, code string, c Client) (string, error) {
	r, env, err := s.resolve(db, token)
	if err != nil {
		return "", err
	}
	if closed(env.Status) {
		return "", conflict("this request is closed")
	}
	var sess string
	var failure error
	var o outbox
	err = clean(db).Transaction(func(tx *gorm.DB) error {
		locked, err := lockEnvelope(tx, env.TenantID, env.ID)
		if err != nil {
			return err
		}
		var cur models.ESignRecipient
		if err := clean(tx).Where("id = ?", r.ID).First(&cur).Error; err != nil {
			return err
		}
		now := s.Now()
		if cur.LockedUntil != nil && now.Before(*cur.LockedUntil) {
			failure = ErrLocked
			return nil
		}
		ok := false
		switch env.VerifyMethod {
		case VerifyLink:
			ok = true
		case VerifyAccessCode:
			ok = s.Keys.CodeMatches(cur.ID, code, cur.AccessCodeHash)
		default:
			live := cur.CodeHash != "" && cur.CodeExpiresAt != nil && now.Before(*cur.CodeExpiresAt) && cur.CodeTries < s.CodeTries
			ok = live && s.Keys.CodeMatches(cur.ID, code, cur.CodeHash)
		}
		if ok {
			sess, err = s.startSession(tx, locked, &cur, c, env.VerifyMethod, &o)
			return err
		}
		// a wrong code: count it, and lock after too many in a row
		upd := map[string]interface{}{"code_tries": cur.CodeTries + 1, "code_failures": cur.CodeFailures + 1}
		if cur.CodeTries+1 >= s.CodeTries {
			upd["code_hash"] = "" // this code stops working; a new one must be sent
		}
		failure = invalid("that code is not right, or it has expired. Check the latest email, or ask for a new code")
		if cur.CodeFailures+1 >= s.LockAfter {
			until := now.Add(s.LockFor)
			upd["locked_until"], upd["code_failures"], upd["code_hash"] = until, 0, ""
			failure = ErrLocked
			if err := clean(tx).Model(&models.ESignRecipient{}).Where("id = ?", cur.ID).Updates(upd).Error; err != nil {
				return err
			}
			if err := s.event(tx, locked, &cur, s.recipientActor(&cur, c), EvLocked, map[string]interface{}{"until": until}); err != nil {
				return err
			}
			return s.notifySender(tx, locked, nil, "LOCKED", cur.Name+" was locked out of "+locked.Title+" for 30 minutes after too many wrong codes.", false)
		}
		if err := clean(tx).Model(&models.ESignRecipient{}).Where("id = ?", cur.ID).Updates(upd).Error; err != nil {
			return err
		}
		return s.event(tx, locked, &cur, s.recipientActor(&cur, c), EvCodeFailed, nil)
	})
	if err != nil {
		return "", err
	}
	if failure != nil {
		return "", failure
	}
	s.flush(&o)
	return sess, nil
}

// AppSession lets a signed-in 360IQ user who is a recipient sign from inside
// the app: their login is the verification, so no code is emailed. It returns
// the link token and a session for the signing page.
func (s *Service) AppSession(db *gorm.DB, a Sender, envID, rid uuid.UUID) (token, session string, err error) {
	if a.User == nil {
		return "", "", ErrForbidden
	}
	var o outbox
	err = clean(db).Transaction(func(tx *gorm.DB) error {
		env, err := lockEnvelope(tx, a.TenantID, envID)
		if err != nil {
			return err
		}
		var r models.ESignRecipient
		if err := clean(tx).Where("envelope_id = ? AND id = ?", envID, rid).First(&r).Error; err != nil {
			return ErrNotFound
		}
		mine := (r.UserID != nil && *r.UserID == a.UserID) || strings.EqualFold(r.Email, strings.TrimSpace(a.User.Email))
		if !mine || r.Role == RoleCC {
			return ErrNotFound
		}
		if closed(env.Status) || env.Status == StatusDraft {
			return conflict("this request is closed")
		}
		if r.TokenHash == "" {
			return conflict("it is not your turn yet: you will be told when it is")
		}
		token = s.Keys.LinkToken(r.ID, r.TokenVersion)
		session, err = s.startSession(tx, env, &r, Client{IP: a.IP, Device: a.Device}, VerifyAppSession, &o)
		return err
	})
	if err != nil {
		return "", "", err
	}
	s.flush(&o)
	return token, session, nil
}

// session checks the session token that verification gave the signing page.
func (s *Service) session(db *gorm.DB, token, session string) (*models.ESignRecipient, *models.ESignEnvelope, error) {
	r, env, err := s.resolve(db, token)
	if err != nil {
		return nil, nil, err
	}
	if session == "" || r.SessionHash == "" || r.SessionExpiresAt == nil || s.Now().After(*r.SessionExpiresAt) ||
		HashToken(session) != r.SessionHash {
		return nil, nil, ErrSession
	}
	s.expireIfDue(db, env)
	return r, env, nil
}

// SignerField is a field as the signer sees it.
type SignerField struct {
	ID       uuid.UUID `json:"id"`
	Type     string    `json:"type"`
	Page     int       `json:"page"`
	X        float64   `json:"x"`
	Y        float64   `json:"y"`
	W        float64   `json:"w"`
	H        float64   `json:"h"`
	Required bool      `json:"required"`
	Label    string    `json:"label"`
	Value    string    `json:"value"`
}

// SigningView is everything the signing page shows. It holds nothing about
// other people or other documents.
type SigningView struct {
	EnvelopeStatus string        `json:"envelope_status"`
	Sealing        bool          `json:"sealing"` // everyone acted; the sealed copy is being made
	Title          string        `json:"title"`
	SenderName     string        `json:"sender_name"`
	Organisation   string        `json:"organisation"`
	Message        string        `json:"message"`
	RecipientName  string        `json:"recipient_name"`
	Role           string        `json:"role"`
	Status         string        `json:"status"`
	CanAct         bool          `json:"can_act"`
	Done           bool          `json:"done"`
	CanDownload    bool          `json:"can_download"`
	ExpiresAt      *time.Time    `json:"expires_at"`
	Pages          int           `json:"pages"`
	Fields         []SignerField `json:"fields"`
	Today          string        `json:"today"`
	ConsentVersion string        `json:"consent_version"`
	ConsentText    string        `json:"consent_text"`
	PrivacyVersion string        `json:"privacy_version"`
	PrivacyText    string        `json:"privacy_text"`
}

// View returns the signing page's data.
func (s *Service) View(db *gorm.DB, token, session string) (*SigningView, error) {
	r, env, err := s.session(db, token, session)
	if err != nil {
		return nil, err
	}
	var fs []models.ESignField
	if err := clean(db).Where("envelope_id = ? AND recipient_id = ?", env.ID, r.ID).Order("page ASC, y ASC, x ASC").Find(&fs).Error; err != nil {
		return nil, err
	}
	v := &SigningView{
		EnvelopeStatus: env.Status, Sealing: env.CompletedAt != nil && env.Status != StatusCompleted, Title: env.Title, SenderName: env.SenderName,
		Organisation: orgName(db, env.TenantID), Message: env.Message, RecipientName: r.Name, Role: r.Role, Status: r.Status,
		ExpiresAt: env.ExpiresAt, Pages: env.OriginalPages, Today: fmtDate(s.Now()), Fields: []SignerField{},
		ConsentVersion: ConsentVersion, ConsentText: ConsentText, PrivacyVersion: PrivacyVersion, PrivacyText: PrivacyText,
	}
	v.Done = done(r.Status)
	v.CanAct = open(env) && acts(r.Role) && pending(r.Status)
	v.CanDownload = env.Status == StatusCompleted || r.Status == RSigned || r.Status == RApproved || r.Role == RoleViewer
	for _, f := range fs {
		v.Fields = append(v.Fields, SignerField{ID: f.ID, Type: f.Type, Page: f.Page, X: f.X, Y: f.Y, W: f.W, H: f.H, Required: f.Required, Label: f.Label, Value: f.Value})
	}
	return v, nil
}

// readPinned reads the pinned original (or the sealed file once completed) and
// checks its hash, so a signer only ever sees the bytes that were sent.
func (s *Service) readPinned(env *models.ESignEnvelope) ([]byte, error) {
	path, want := env.OriginalPath, env.OriginalHash
	if env.Status == StatusCompleted && env.FinalPath != "" {
		path, want = env.FinalPath, env.FinalHash
	}
	data, err := s.Files.Read(env.TenantID, path)
	if err != nil {
		return nil, ErrUnavailable
	}
	if SHA256Hex(data) != want {
		log.Printf("esign: stored file of envelope %s does not match its recorded hash", env.ID)
		return nil, ErrUnavailable
	}
	return data, nil
}

// Document returns the PDF for the signing page and records the view.
func (s *Service) Document(db *gorm.DB, token, session string, c Client) ([]byte, error) {
	r, env, err := s.session(db, token, session)
	if err != nil {
		return nil, err
	}
	data, err := s.readPinned(env)
	if err != nil {
		return nil, err
	}
	err = clean(db).Transaction(func(tx *gorm.DB) error {
		locked, err := lockEnvelope(tx, env.TenantID, env.ID)
		if err != nil {
			return err
		}
		var recent int64
		clean(tx).Model(&models.ESignEvent{}).Where("envelope_id = ? AND recipient_id = ? AND event = ? AND created_at > ?", env.ID, r.ID, EvViewed, s.Now().Add(-5*time.Minute)).Count(&recent)
		if recent > 0 {
			return nil
		}
		return s.event(tx, locked, r, s.recipientActor(r, c), EvViewed, nil)
	})
	if err != nil {
		return nil, err
	}
	return data, nil
}

// SignInput is what the signer submits.
type SignInput struct {
	Consent         bool              `json:"consent"`
	ConsentVersion  string            `json:"consent_version"`  // the statement the person saw
	PrivacyVersion  string            `json:"privacy_version"`  // the notice the person saw
	SignatureMethod string            `json:"signature_method"` // DRAW | TYPE | UPLOAD
	Signature       string            `json:"signature"`        // PNG data URL
	Initials        string            `json:"initials"`         // PNG data URL, when there are initials fields
	Values          map[string]string `json:"values"`           // field id -> text, for name and text fields
}

// consentRecord is what the trail keeps about what a person agreed to.
func consentRecord(consentVersion, privacyVersion string) (map[string]interface{}, error) {
	if consentVersion != ConsentVersion || privacyVersion != PrivacyVersion {
		return nil, conflict("the signing terms have changed since this page was opened. Reload the page to read them")
	}
	return map[string]interface{}{
		"consent": true, "consent_version": ConsentVersion, "consent_sha256": textHash(ConsentText),
		"privacy_version": PrivacyVersion, "privacy_sha256": textHash(PrivacyText),
	}, nil
}

const maxImageBytes = 400 << 10

func checkImage(dataURL string) ([]byte, error) {
	b, err := DecodePNGDataURL(dataURL)
	if err != nil {
		return nil, invalid("%s", err.Error())
	}
	if len(b) > maxImageBytes {
		return nil, invalid("the signature image is too large")
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || cfg.Width < 10 || cfg.Height < 5 || cfg.Width > 4000 || cfg.Height > 4000 {
		return nil, invalid("the signature image could not be read")
	}
	return b, nil
}

// actable loads the recipient for an action, under the envelope lock.
func (s *Service) actable(tx *gorm.DB, env *models.ESignEnvelope, r *models.ESignRecipient) (*models.ESignEnvelope, *models.ESignRecipient, error) {
	locked, err := lockEnvelope(tx, env.TenantID, env.ID)
	if err != nil {
		return nil, nil, err
	}
	if !open(locked) {
		return nil, nil, conflict("this request is no longer open")
	}
	var cur models.ESignRecipient
	if err := clean(tx).Where("id = ?", r.ID).First(&cur).Error; err != nil {
		return nil, nil, err
	}
	if !pending(cur.Status) {
		return nil, nil, conflict("you have already responded")
	}
	return locked, &cur, nil
}

// afterAct runs at the end of a signature or an approval, under the envelope
// lock: it moves the status on, notifies the next people, and when everyone
// has acted sets completed_at, the marker that completion runs from.
func (s *Service) afterAct(tx *gorm.DB, env *models.ESignEnvelope, o *outbox) (bool, error) {
	if err := s.refreshStatus(tx, env); err != nil {
		return false, err
	}
	recs, err := loadRecipients(tx, env.ID)
	if err != nil {
		return false, err
	}
	if !allActed(recs) {
		return false, s.advance(tx, env, o)
	}
	now := s.Now()
	if err := clean(tx).Model(&models.ESignEnvelope{}).Where("id = ? AND completed_at IS NULL", env.ID).
		Updates(map[string]interface{}{"completed_at": now, "updated_at": now}).Error; err != nil {
		return false, err
	}
	env.CompletedAt = &now
	return true, s.event(tx, env, nil, system(), EvAllActed, nil)
}

// Sign records a signer's signature and field values.
func (s *Service) Sign(db *gorm.DB, token, session string, in SignInput, c Client) (string, error) {
	r, env, err := s.session(db, token, session)
	if err != nil {
		return "", err
	}
	if r.Role != RoleSigner {
		return "", invalid("you are asked to %s, not to sign", map[string]string{RoleApprover: "approve", RoleViewer: "view"}[r.Role])
	}
	if !in.Consent {
		return "", invalid("agree to sign electronically first")
	}
	agreed, err := consentRecord(in.ConsentVersion, in.PrivacyVersion)
	if err != nil {
		return "", err
	}
	method := strings.ToUpper(strings.TrimSpace(in.SignatureMethod))
	if method != "DRAW" && method != "TYPE" && method != "UPLOAD" {
		return "", invalid("create your signature by drawing, typing or uploading it")
	}
	if _, err := checkImage(in.Signature); err != nil {
		return "", err
	}
	var o outbox
	complete := false
	err = clean(db).Transaction(func(tx *gorm.DB) error {
		locked, cur, err := s.actable(tx, env, r)
		if err != nil {
			return err
		}
		var fs []models.ESignField
		if err := clean(tx).Where("envelope_id = ? AND recipient_id = ?", env.ID, cur.ID).Find(&fs).Error; err != nil {
			return err
		}
		now := s.Now()
		initials := ""
		for i := range fs {
			f := &fs[i]
			v := ""
			switch f.Type {
			case FieldSignature:
				v = "signature"
			case FieldInitials:
				if strings.TrimSpace(in.Initials) == "" {
					return invalid("add your initials")
				}
				if _, err := checkImage(in.Initials); err != nil {
					return err
				}
				initials, v = in.Initials, "initials"
			case FieldDate:
				v = fmtDate(now) // the signing date is set by the server, not typed
			case FieldName:
				v = squash(in.Values[f.ID.String()])
				if v == "" {
					v = cur.Name
				}
				v = clip(v, 120)
			case FieldText:
				v = clip(strings.TrimSpace(in.Values[f.ID.String()]), 500)
				if v == "" && f.Required {
					label := f.Label
					if label == "" {
						label = "the text field"
					}
					return invalid("fill in %s", label)
				}
			}
			if v == "" {
				continue
			}
			if err := clean(tx).Model(&models.ESignField{}).Where("id = ?", f.ID).Updates(map[string]interface{}{"value": v, "filled_at": now}).Error; err != nil {
				return err
			}
		}
		if err := clean(tx).Model(&models.ESignRecipient{}).Where("id = ?", cur.ID).Updates(map[string]interface{}{
			"status": RSigned, "completed_at": now, "signature_method": method, "signature_image": in.Signature, "initials_image": initials,
			"sign_ip": clip(c.IP, 64), "sign_device": clip(c.Device, 400), "viewed_at": coalesce(cur.ViewedAt, now),
		}).Error; err != nil {
			return err
		}
		cur.Status = RSigned
		agreed["fields"], agreed["signature_method"] = len(fs), method
		if err := s.event(tx, locked, cur, s.recipientActor(cur, c), EvSigned, agreed); err != nil {
			return err
		}
		if err := s.notifySender(tx, locked, &o, "SIGNED", cur.Name+" signed "+locked.Title+".", true); err != nil {
			return err
		}
		complete, err = s.afterAct(tx, locked, &o)
		return err
	})
	if err != nil {
		return "", err
	}
	s.flush(&o)
	if complete {
		s.queueComplete(env.TenantID, env.ID)
	}
	return s.statusOf(db, env.ID), nil
}

func coalesce(t *time.Time, d time.Time) time.Time {
	if t != nil {
		return *t
	}
	return d
}

func (s *Service) statusOf(db *gorm.DB, id uuid.UUID) string {
	var st string
	clean(db).Model(&models.ESignEnvelope{}).Where("id = ?", id).Pluck("status", &st)
	return st
}

// queueComplete starts completion after the transaction that set completed_at.
// If this is lost (a crash), the sweep queues it again from completed_at.
func (s *Service) queueComplete(tenantID string, id uuid.UUID) {
	if s.Queue != nil {
		if err := s.Queue.Enqueue(context.Background(), tenantID, id.String()); err == nil {
			return
		} else {
			log.Printf("esign: queueing completion of %s: %v (the sweep will retry)", id, err)
		}
	}
	s.Background(func() {
		if err := s.Complete(s.db(), tenantID, id); err != nil {
			log.Printf("esign: completing %s: %v (the sweep will retry)", id, err)
		}
	})
}

// Approve records an approver's approval.
func (s *Service) Approve(db *gorm.DB, token, session string, consent bool, consentVersion, privacyVersion string, c Client) (string, error) {
	r, env, err := s.session(db, token, session)
	if err != nil {
		return "", err
	}
	if r.Role != RoleApprover {
		return "", invalid("you are not asked to approve this document")
	}
	if !consent {
		return "", invalid("confirm your approval first")
	}
	agreed, err := consentRecord(consentVersion, privacyVersion)
	if err != nil {
		return "", err
	}
	var o outbox
	complete := false
	err = clean(db).Transaction(func(tx *gorm.DB) error {
		locked, cur, err := s.actable(tx, env, r)
		if err != nil {
			return err
		}
		now := s.Now()
		if err := clean(tx).Model(&models.ESignRecipient{}).Where("id = ?", cur.ID).Updates(map[string]interface{}{
			"status": RApproved, "completed_at": now, "sign_ip": clip(c.IP, 64), "sign_device": clip(c.Device, 400), "viewed_at": coalesce(cur.ViewedAt, now),
		}).Error; err != nil {
			return err
		}
		if err := s.event(tx, locked, cur, s.recipientActor(cur, c), EvApproved, agreed); err != nil {
			return err
		}
		if err := s.notifySender(tx, locked, &o, "APPROVED", cur.Name+" approved "+locked.Title+".", true); err != nil {
			return err
		}
		complete, err = s.afterAct(tx, locked, &o)
		return err
	})
	if err != nil {
		return "", err
	}
	s.flush(&o)
	if complete {
		s.queueComplete(env.TenantID, env.ID)
	}
	return s.statusOf(db, env.ID), nil
}

// Decline stops the envelope: a signer declines, or an approver rejects, with a
// reason. Everyone who still had something to do is told it was withdrawn.
func (s *Service) Decline(db *gorm.DB, token, session, reason string, c Client) error {
	r, env, err := s.session(db, token, session)
	if err != nil {
		return err
	}
	if !acts(r.Role) {
		return invalid("there is nothing to decline")
	}
	reason = clip(strings.TrimSpace(reason), 1000)
	if reason == "" {
		return invalid("give a reason")
	}
	var o outbox
	err = clean(db).Transaction(func(tx *gorm.DB) error {
		locked, cur, err := s.actable(tx, env, r)
		if err != nil {
			return err
		}
		now := s.Now()
		st, ev, word := RDeclined, EvDeclined, "declined to sign"
		if cur.Role == RoleApprover {
			st, ev, word = RRejected, EvRejected, "rejected"
		}
		if err := clean(tx).Model(&models.ESignRecipient{}).Where("id = ?", cur.ID).Updates(map[string]interface{}{
			"status": st, "completed_at": now, "decline_reason": reason, "sign_ip": clip(c.IP, 64), "sign_device": clip(c.Device, 400),
		}).Error; err != nil {
			return err
		}
		if err := s.event(tx, locked, cur, s.recipientActor(cur, c), ev, map[string]interface{}{"reason": reason}); err != nil {
			return err
		}
		if err := clean(tx).Model(&models.ESignEnvelope{}).Where("id = ?", env.ID).Updates(map[string]interface{}{
			"status": StatusDeclined, "declined_at": now, "purge_after": now.Add(s.KeepIncomplete), "updated_at": now,
		}).Error; err != nil {
			return err
		}
		locked.Status = StatusDeclined
		recs, err := loadRecipients(tx, env.ID)
		if err != nil {
			return err
		}
		org := orgName(tx, env.TenantID)
		for i := range recs {
			o2 := &recs[i]
			if o2.ID != cur.ID && o2.Role != RoleCC && pending(o2.Status) {
				o.add(closedMail(s, locked, o2, org, StatusDeclined, ""))
			}
		}
		return s.notifySender(tx, locked, &o, ev, cur.Name+" "+word+" "+locked.Title+". Reason: "+reason, true)
	})
	if err != nil {
		return err
	}
	s.flush(&o)
	return nil
}

// Copy returns the signer's copy: the sealed file once everyone has signed,
// before that the original with this signer's own fields on it.
func (s *Service) Copy(db *gorm.DB, token, session string, c Client) ([]byte, string, error) {
	r, env, err := s.session(db, token, session)
	if err != nil {
		return nil, "", err
	}
	var data []byte
	name := safeFileName(env.Title)
	switch {
	case env.Status == StatusCompleted:
		if data, err = s.readPinned(env); err != nil {
			return nil, "", err
		}
		name += " (signed).pdf"
	case r.Status == RSigned:
		orig, err := s.readPinned(env)
		if err != nil {
			return nil, "", err
		}
		stamps, err := s.stamps(db, env.ID, &r.ID)
		if err != nil {
			return nil, "", err
		}
		if data, err = StampPDF(orig, stamps); err != nil {
			return nil, "", ErrUnavailable
		}
		name += " (your copy).pdf"
	case r.Status == RApproved || r.Role == RoleViewer:
		if data, err = s.readPinned(env); err != nil {
			return nil, "", err
		}
		name += ".pdf"
	default:
		return nil, "", conflict("your copy is ready after you sign")
	}
	_ = clean(db).Transaction(func(tx *gorm.DB) error {
		locked, err := lockEnvelope(tx, env.TenantID, env.ID)
		if err != nil {
			return err
		}
		return s.event(tx, locked, r, s.recipientActor(r, c), EvCopyDownloaded, nil)
	})
	return data, name, nil
}

func safeFileName(s string) string {
	s = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`\/:*?"<>|`, r) || r < 32 {
			return '-'
		}
		return r
	}, squash(s))
	if s == "" {
		s = "document"
	}
	return clip(s, 100)
}

// Verification of a sealed file, for the public verify page.
type SealCheck struct {
	Sealed      bool       `json:"sealed"`
	SealValid   bool       `json:"seal_valid"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
	Reference   string     `json:"reference,omitempty"`
}

// CheckSeal answers whether a file with this SHA-256 was sealed by 360IQ. It
// returns no names, addresses or titles.
func (s *Service) CheckSeal(db *gorm.DB, sha string) (*SealCheck, error) {
	sha = strings.ToLower(strings.TrimSpace(sha))
	if len(sha) != 64 || strings.Trim(sha, "0123456789abcdef") != "" {
		return nil, invalid("enter the 64-character SHA-256 of the file")
	}
	var env models.ESignEnvelope
	if err := clean(db).Where("final_hash = ? AND status = ?", sha, StatusCompleted).First(&env).Error; err != nil {
		return &SealCheck{}, nil
	}
	return &SealCheck{
		Sealed: true, SealValid: s.Keys.SealValid(env.SealKeyID, env.ID.String(), env.FinalHash, env.Seal),
		CompletedAt: env.SealedAt, Reference: env.ID.String(),
	}, nil
}
