package esign

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"

	"backend/models"
	"backend/pkg/response"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

// Permission codes (existing document permissions: sending is signing work).
const (
	PermSend = "documents.sign"
	PermView = "documents.read"
	// PermSensitive lets the sender see ProfileIQ people's addresses.
	PermSensitive = "profiles.view_sensitive"
)

// Handler serves the sender's endpoints (signed in) and the signer's (public).
type Handler struct{ svc *Service }

// NewHandler returns the HTTP handler.
func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

// Service returns the service behind the handler.
func (h *Handler) Service() *Service { return h.svc }

func (h *Handler) sender(c echo.Context) (*gorm.DB, Sender, error) {
	tenantID, _ := c.Get("tenantID").(string)
	db, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantID == "" {
		return nil, Sender{}, errors.New("missing tenant context")
	}
	user, _ := c.Get("user").(*models.User)
	s, _ := c.Get("user_id").(string)
	uid, err := uuid.Parse(s)
	if err != nil {
		return nil, Sender{}, errors.New("missing user context")
	}
	// Only the permission middleware puts the user in the context. The inbox,
	// notification and in-app signing routes need no permission, so load it here.
	if user == nil {
		var u models.User
		if err := clean(db).Where("tenant_id = ? AND id = ?", tenantID, uid).First(&u).Error; err != nil {
			return nil, Sender{}, errors.New("missing user context")
		}
		user = &u
	}
	return db, Sender{UserID: uid, TenantID: tenantID, User: user, IP: c.RealIP(), Device: c.Request().UserAgent()}, nil
}

func fail(c echo.Context, err error) error {
	switch {
	case errors.Is(err, ErrNotFound):
		return c.JSON(http.StatusNotFound, response.Error("Not found"))
	case errors.Is(err, ErrForbidden):
		return c.JSON(http.StatusForbidden, response.Error("You do not have access to this."))
	case errors.Is(err, ErrInvalid):
		return c.JSON(http.StatusBadRequest, response.Error(UserMessage(err)))
	case errors.Is(err, ErrConflict):
		return c.JSON(http.StatusConflict, response.Error(UserMessage(err)))
	case errors.Is(err, ErrUnavailable):
		return c.JSON(http.StatusServiceUnavailable, response.Error("The file could not be read right now. Please try again."))
	case errors.Is(err, ErrLink):
		return c.JSON(http.StatusNotFound, response.Error("This link does not work. It may have been replaced by a newer one; check your latest email."))
	case errors.Is(err, ErrSession):
		return c.JSON(http.StatusUnauthorized, response.Error("Please verify again to continue."))
	case errors.Is(err, ErrLocked):
		return c.JSON(http.StatusLocked, response.Error("Too many wrong codes. For your security this link is locked for 30 minutes."))
	case errors.Is(err, ErrTooMany):
		return c.JSON(http.StatusTooManyRequests, response.Error(UserMessage(err)))
	}
	log.Printf("esign: %v", err)
	return c.JSON(http.StatusInternalServerError, response.Error("Something went wrong. Please try again."))
}

func decode(c echo.Context, v interface{}, limit int64) error {
	if err := json.NewDecoder(io.LimitReader(c.Request().Body, limit)).Decode(v); err != nil {
		return invalid("invalid request body")
	}
	return nil
}

func param(c echo.Context, name string) (uuid.UUID, error) {
	id, err := uuid.Parse(strings.TrimSpace(c.Param(name)))
	if err != nil {
		return uuid.Nil, invalid("invalid id")
	}
	return id, nil
}

// auditRequest names the action for the audit middleware, which writes the
// audit row of each sender action. Details hold ids, never personal data.
func auditRequest(c echo.Context, action string, id uuid.UUID, details map[string]interface{}) {
	b, _ := json.Marshal(details)
	c.Set("audit_action", action)
	c.Set("audit_resource", "esign")
	c.Set("audit_resource_id", id.String())
	c.Set("audit_details", string(b))
}

func (h *Handler) detail(c echo.Context, db *gorm.DB, a Sender, id uuid.UUID, status int) error {
	v, err := h.svc.Detail(db, a, id)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(status, response.Success(v))
}

// ---- sender ----

// People suggests users and ProfileIQ people. GET /esign/people?q=
func (h *Handler) People(c echo.Context) error {
	db, a, err := h.sender(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	out, err := h.svc.Suggest(db, a, c.QueryParam("q"), !HasPermission(db, a.User, PermSensitive))
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.Success(out))
}

// List returns the envelopes of a document or contract. GET /esign/envelopes?document_id= | contract_id=
func (h *Handler) List(c echo.Context) error {
	db, a, err := h.sender(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	var docID uuid.UUID
	if s := c.QueryParam("contract_id"); s != "" {
		cid, err := uuid.Parse(s)
		if err != nil {
			return fail(c, invalid("invalid contract id"))
		}
		if docID, err = h.svc.ContractDocument(db, a, cid); err != nil {
			return fail(c, err)
		}
	} else if docID, err = uuid.Parse(c.QueryParam("document_id")); err != nil {
		return fail(c, invalid("a document_id or contract_id is required"))
	}
	out, err := h.svc.List(db, a, docID)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.Success(out))
}

type createBody struct {
	EnvelopeInput
	Send bool `json:"send"`
}

// Create saves a draft, and sends it when send is true. POST /esign/envelopes
func (h *Handler) Create(c echo.Context) error {
	db, a, err := h.sender(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	var body createBody
	if err := decode(c, &body, 512<<10); err != nil {
		return fail(c, err)
	}
	env, err := h.svc.CreateDraft(db, a, body.EnvelopeInput)
	if err != nil {
		return fail(c, err)
	}
	action := "ESIGN_DRAFT"
	if body.Send {
		if err := h.svc.Send(db, a, env.ID); err != nil {
			// the draft stays, so the sender can fix it and send again
			auditRequest(c, action, env.ID, map[string]interface{}{"document_id": env.DocumentID})
			return fail(c, err)
		}
		action = "ESIGN_SEND"
	}
	auditRequest(c, action, env.ID, map[string]interface{}{"document_id": env.DocumentID, "recipients": len(body.Recipients), "fields": len(body.Fields)})
	return h.detail(c, db, a, env.ID, http.StatusCreated)
}

// Get returns one envelope. GET /esign/envelopes/:id
func (h *Handler) Get(c echo.Context) error {
	db, a, err := h.sender(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	id, err := param(c, "id")
	if err != nil {
		return fail(c, err)
	}
	return h.detail(c, db, a, id, http.StatusOK)
}

// Update replaces a draft. PUT /esign/envelopes/:id
func (h *Handler) Update(c echo.Context) error {
	db, a, err := h.sender(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	id, err := param(c, "id")
	if err != nil {
		return fail(c, err)
	}
	var body createBody
	if err := decode(c, &body, 512<<10); err != nil {
		return fail(c, err)
	}
	if err := h.svc.UpdateDraft(db, a, id, body.EnvelopeInput); err != nil {
		return fail(c, err)
	}
	action := "ESIGN_DRAFT_UPDATE"
	if body.Send {
		if err := h.svc.Send(db, a, id); err != nil {
			auditRequest(c, action, id, nil)
			return fail(c, err)
		}
		action = "ESIGN_SEND"
	}
	auditRequest(c, action, id, map[string]interface{}{"recipients": len(body.Recipients), "fields": len(body.Fields)})
	return h.detail(c, db, a, id, http.StatusOK)
}

// Delete removes a draft. DELETE /esign/envelopes/:id
func (h *Handler) Delete(c echo.Context) error {
	db, a, err := h.sender(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	id, err := param(c, "id")
	if err != nil {
		return fail(c, err)
	}
	if err := h.svc.DeleteDraft(db, a, id); err != nil {
		return fail(c, err)
	}
	auditRequest(c, "ESIGN_DRAFT_DELETE", id, nil)
	return c.JSON(http.StatusOK, response.SuccessWithMessage("Draft deleted", nil))
}

// Send sends a draft. POST /esign/envelopes/:id/send
func (h *Handler) Send(c echo.Context) error {
	db, a, err := h.sender(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	id, err := param(c, "id")
	if err != nil {
		return fail(c, err)
	}
	if err := h.svc.Send(db, a, id); err != nil {
		return fail(c, err)
	}
	auditRequest(c, "ESIGN_SEND", id, nil)
	return h.detail(c, db, a, id, http.StatusOK)
}

// Remind emails a reminder. POST /esign/envelopes/:id/remind {recipient_id?}
func (h *Handler) Remind(c echo.Context) error {
	db, a, err := h.sender(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	id, err := param(c, "id")
	if err != nil {
		return fail(c, err)
	}
	var body struct {
		RecipientID *uuid.UUID `json:"recipient_id"`
	}
	_ = decode(c, &body, 4<<10)
	n, err := h.svc.Remind(db, a, id, body.RecipientID)
	if err != nil {
		return fail(c, err)
	}
	auditRequest(c, "ESIGN_REMIND", id, map[string]interface{}{"reminded": n, "recipient_id": body.RecipientID})
	return h.detail(c, db, a, id, http.StatusOK)
}

// Resend sends a new link. POST /esign/envelopes/:id/recipients/:rid/resend
func (h *Handler) Resend(c echo.Context) error {
	db, a, err := h.sender(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	id, err := param(c, "id")
	if err != nil {
		return fail(c, err)
	}
	rid, err := param(c, "rid")
	if err != nil {
		return fail(c, err)
	}
	if err := h.svc.Resend(db, a, id, rid); err != nil {
		return fail(c, err)
	}
	auditRequest(c, "ESIGN_RESEND", id, map[string]interface{}{"recipient_id": rid})
	return h.detail(c, db, a, id, http.StatusOK)
}

// Replace changes a recipient's email. POST /esign/envelopes/:id/recipients/:rid/replace {email, name}
func (h *Handler) Replace(c echo.Context) error {
	db, a, err := h.sender(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	id, err := param(c, "id")
	if err != nil {
		return fail(c, err)
	}
	rid, err := param(c, "rid")
	if err != nil {
		return fail(c, err)
	}
	var body struct {
		Email string `json:"email"`
		Name  string `json:"name"`
	}
	if err := decode(c, &body, 4<<10); err != nil {
		return fail(c, err)
	}
	if err := h.svc.Replace(db, a, id, rid, body.Email, body.Name); err != nil {
		return fail(c, err)
	}
	auditRequest(c, "ESIGN_REPLACE_EMAIL", id, map[string]interface{}{"recipient_id": rid})
	return h.detail(c, db, a, id, http.StatusOK)
}

// Cancel withdraws a request. POST /esign/envelopes/:id/cancel {reason}
func (h *Handler) Cancel(c echo.Context) error {
	db, a, err := h.sender(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	id, err := param(c, "id")
	if err != nil {
		return fail(c, err)
	}
	var body struct {
		Reason string `json:"reason"`
	}
	_ = decode(c, &body, 8<<10)
	if err := h.svc.Cancel(db, a, id, body.Reason); err != nil {
		return fail(c, err)
	}
	auditRequest(c, "ESIGN_CANCEL", id, nil)
	return h.detail(c, db, a, id, http.StatusOK)
}

// Audit downloads the audit trail. GET /esign/envelopes/:id/audit?format=json|pdf
func (h *Handler) Audit(c echo.Context) error {
	db, a, err := h.sender(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	id, err := param(c, "id")
	if err != nil {
		return fail(c, err)
	}
	if c.QueryParam("format") == "pdf" {
		b, err := h.svc.AuditPDF(db, a, id)
		if err != nil {
			return fail(c, err)
		}
		c.Response().Header().Set("Content-Disposition", `attachment; filename="audit-trail-`+id.String()+`.pdf"`)
		return c.Blob(http.StatusOK, "application/pdf", b)
	}
	b, err := h.svc.ExportAudit(db, a, id)
	if err != nil {
		return fail(c, err)
	}
	c.Response().Header().Set("Content-Disposition", `attachment; filename="audit-trail-`+id.String()+`.json"`)
	return c.Blob(http.StatusOK, "application/json", b)
}

// File downloads the sealed PDF (or the original while in progress). GET /esign/envelopes/:id/file
func (h *Handler) File(c echo.Context) error {
	db, a, err := h.sender(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	id, err := param(c, "id")
	if err != nil {
		return fail(c, err)
	}
	b, name, err := h.svc.SignedFile(db, a, id)
	if err != nil {
		return fail(c, err)
	}
	c.Response().Header().Set("Content-Disposition", `attachment; filename="`+strings.ReplaceAll(name, `"`, "")+`"`)
	return c.Blob(http.StatusOK, "application/pdf", b)
}

// Restart cancels a request that is out and saves a copy as a new draft.
// POST /esign/envelopes/:id/restart
func (h *Handler) Restart(c echo.Context) error {
	db, a, err := h.sender(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	id, err := param(c, "id")
	if err != nil {
		return fail(c, err)
	}
	env, err := h.svc.Restart(db, a, id)
	if err != nil {
		return fail(c, err)
	}
	auditRequest(c, "ESIGN_RESTART", id, map[string]interface{}{"new_envelope_id": env.ID})
	return h.detail(c, db, a, env.ID, http.StatusCreated)
}

// ContractSigners prefills recipients from a contract. GET /esign/contract-signers?contract_id=
func (h *Handler) ContractSigners(c echo.Context) error {
	db, a, err := h.sender(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	cid, err := uuid.Parse(c.QueryParam("contract_id"))
	if err != nil {
		return fail(c, invalid("invalid contract id"))
	}
	out, err := h.svc.ContractSigners(db, a, cid, !HasPermission(db, a.User, PermSensitive))
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.Success(out))
}

// Inbox lists requests for the signed-in user. GET /esign/inbox
func (h *Handler) Inbox(c echo.Context) error {
	db, a, err := h.sender(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	out, err := h.svc.Inbox(db, a)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.Success(out))
}

// SignInApp opens a signing session for the signed-in user, verified by their
// 360IQ login. POST /esign/envelopes/:id/recipients/:rid/session
func (h *Handler) SignInApp(c echo.Context) error {
	db, a, err := h.sender(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	id, err := param(c, "id")
	if err != nil {
		return fail(c, err)
	}
	rid, err := param(c, "rid")
	if err != nil {
		return fail(c, err)
	}
	token, sess, err := h.svc.AppSession(db, a, id, rid)
	if err != nil {
		return fail(c, err)
	}
	noStore(c)
	return c.JSON(http.StatusOK, response.Success(map[string]string{"token": token, "session": sess}))
}

// Notifications lists the caller's signing notifications. GET /esign/notifications?unread=1
func (h *Handler) Notifications(c echo.Context) error {
	db, a, err := h.sender(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	items, unread, err := h.svc.Notifications(db, a, c.QueryParam("unread") == "1")
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.Success(map[string]interface{}{"items": items, "unread": unread}))
}

// ReadNotifications marks one or all as read. POST /esign/notifications/read {id?}
func (h *Handler) ReadNotifications(c echo.Context) error {
	db, a, err := h.sender(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	var body struct {
		ID *uuid.UUID `json:"id"`
	}
	_ = decode(c, &body, 4<<10)
	if err := h.svc.MarkRead(db, a, body.ID); err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.SuccessWithMessage("Done", nil))
}

// ---- signer (public) ----
//
// The link token and the session travel in POST bodies only: never in a URL,
// so they never reach request logs or browser history.

type publicBody struct {
	Token   string `json:"token"`
	Session string `json:"session"`
}

func client(c echo.Context) Client {
	return Client{IP: c.RealIP(), Device: c.Request().UserAgent()}
}

func noStore(c echo.Context) {
	hd := c.Response().Header()
	hd.Set("Cache-Control", "no-store")
	hd.Set("Referrer-Policy", "no-referrer")
	hd.Set("X-Robots-Tag", "noindex, nofollow")
}

// PublicOpen: POST /public/esign/open {token}
func (h *Handler) PublicOpen(c echo.Context) error {
	noStore(c)
	var b publicBody
	if err := decode(c, &b, 4<<10); err != nil {
		return fail(c, err)
	}
	st, err := h.svc.OpenLink(h.svc.db(), b.Token, client(c))
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.Success(st))
}

// PublicCode: POST /public/esign/code {token}
func (h *Handler) PublicCode(c echo.Context) error {
	noStore(c)
	var b publicBody
	if err := decode(c, &b, 4<<10); err != nil {
		return fail(c, err)
	}
	if err := h.svc.SendCode(h.svc.db(), b.Token, client(c)); err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.SuccessWithMessage("Code sent", nil))
}

// PublicVerify: POST /public/esign/verify {token, code}
func (h *Handler) PublicVerify(c echo.Context) error {
	noStore(c)
	var b struct {
		publicBody
		Code string `json:"code"`
	}
	if err := decode(c, &b, 4<<10); err != nil {
		return fail(c, err)
	}
	sess, err := h.svc.Verify(h.svc.db(), b.Token, b.Code, client(c))
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.Success(map[string]string{"session": sess}))
}

// PublicView: POST /public/esign/view {token, session}
func (h *Handler) PublicView(c echo.Context) error {
	noStore(c)
	var b publicBody
	if err := decode(c, &b, 4<<10); err != nil {
		return fail(c, err)
	}
	v, err := h.svc.View(h.svc.db(), b.Token, b.Session)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.Success(v))
}

// PublicDocument: POST /public/esign/document {token, session} -> PDF
func (h *Handler) PublicDocument(c echo.Context) error {
	noStore(c)
	var b publicBody
	if err := decode(c, &b, 4<<10); err != nil {
		return fail(c, err)
	}
	data, err := h.svc.Document(h.svc.db(), b.Token, b.Session, client(c))
	if err != nil {
		return fail(c, err)
	}
	return c.Blob(http.StatusOK, "application/pdf", data)
}

// PublicSign: POST /public/esign/sign {token, session, consent, signature_method, signature, initials, values}
func (h *Handler) PublicSign(c echo.Context) error {
	noStore(c)
	var b struct {
		publicBody
		SignInput
	}
	if err := decode(c, &b, 2<<20); err != nil {
		return fail(c, err)
	}
	st, err := h.svc.Sign(h.svc.db(), b.Token, b.Session, b.SignInput, client(c))
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.Success(map[string]string{"envelope_status": st}))
}

// PublicApprove: POST /public/esign/approve {token, session, consent}
func (h *Handler) PublicApprove(c echo.Context) error {
	noStore(c)
	var b struct {
		publicBody
		Consent        bool   `json:"consent"`
		ConsentVersion string `json:"consent_version"`
		PrivacyVersion string `json:"privacy_version"`
	}
	if err := decode(c, &b, 4<<10); err != nil {
		return fail(c, err)
	}
	st, err := h.svc.Approve(h.svc.db(), b.Token, b.Session, b.Consent, b.ConsentVersion, b.PrivacyVersion, client(c))
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.Success(map[string]string{"envelope_status": st}))
}

// PublicDecline: POST /public/esign/decline {token, session, reason}
func (h *Handler) PublicDecline(c echo.Context) error {
	noStore(c)
	var b struct {
		publicBody
		Reason string `json:"reason"`
	}
	if err := decode(c, &b, 8<<10); err != nil {
		return fail(c, err)
	}
	if err := h.svc.Decline(h.svc.db(), b.Token, b.Session, b.Reason, client(c)); err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.SuccessWithMessage("Declined", nil))
}

// PublicCheck answers whether a file hash was sealed by 360IQ. POST /public/esign/check {sha256}
func (h *Handler) PublicCheck(c echo.Context) error {
	noStore(c)
	var b struct {
		SHA256 string `json:"sha256"`
	}
	if err := decode(c, &b, 1<<10); err != nil {
		return fail(c, err)
	}
	out, err := h.svc.CheckSeal(h.svc.db(), b.SHA256)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.Success(out))
}

// PublicCopy: POST /public/esign/copy {token, session} -> PDF
func (h *Handler) PublicCopy(c echo.Context) error {
	noStore(c)
	var b publicBody
	if err := decode(c, &b, 4<<10); err != nil {
		return fail(c, err)
	}
	data, _, err := h.svc.Copy(h.svc.db(), b.Token, b.Session, client(c))
	if err != nil {
		return fail(c, err)
	}
	// no Content-Disposition: the page names the file itself (a cross-origin page cannot read that header)
	return c.Blob(http.StatusOK, "application/pdf", data)
}
