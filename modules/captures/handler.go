package captures

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"backend/models"
	"backend/modules/profiles"
	"backend/pkg/response"
	"backend/services"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

// Handler serves /captures. Route middleware checks capture.create, capture.review
// and profiles.manage; ownership and profiles.view_sensitive are checked here.
type Handler struct{ svc *Service }

// NewHandler returns the captures HTTP handler.
func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

type reqCtx struct {
	actor     profiles.Actor
	db        *gorm.DB
	canReview bool
}

func (h *Handler) ctx(c echo.Context) (*reqCtx, error) {
	tenantID, _ := c.Get("tenantID").(string)
	db, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantID == "" {
		return nil, errors.New("missing tenant context")
	}
	user, _ := c.Get("user").(*models.User)
	uidStr, _ := c.Get("user_id").(string)
	uid, err := uuid.Parse(uidStr)
	if err != nil || user == nil {
		return nil, errors.New("missing user context")
	}
	return &reqCtx{
		db: db, canReview: services.UserHasPermission(clean(db), user, PermReview),
		actor: profiles.Actor{UserID: uid, TenantID: tenantID, User: user, CanSeeSensitive: services.UserHasPermission(clean(db), user, profiles.PermViewSensitive)},
	}, nil
}

func unauthorized(c echo.Context) error {
	return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
}

func fail(c echo.Context, rc *reqCtx, err error) error {
	var dr *DecisionRequired
	switch {
	case errors.As(err, &dr):
		var m *profiles.MatchResult
		if rc != nil {
			m = dr.Match.MaskedForViewer(rc.actor)
		} else {
			m = dr.Match
		}
		return c.JSON(http.StatusConflict, response.ErrorWithData(err.Error(), map[string]interface{}{"decision_required": dr.Entity, "match": m}))
	case errors.Is(err, ErrNotFound), errors.Is(err, profiles.ErrNotFound):
		return c.JSON(http.StatusNotFound, response.Error("Not found"))
	case errors.Is(err, ErrForbidden):
		return c.JSON(http.StatusForbidden, response.Error("You do not have access to this capture."))
	case errors.Is(err, ErrInvalid):
		return c.JSON(http.StatusBadRequest, response.Error(UserMessage(err)))
	case errors.Is(err, profiles.ErrInvalid):
		return c.JSON(http.StatusBadRequest, response.Error(profiles.UserMessage(err)))
	case errors.Is(err, ErrConflict):
		return c.JSON(http.StatusConflict, response.Error(UserMessage(err)))
	case errors.Is(err, profiles.ErrConflict):
		return c.JSON(http.StatusConflict, response.Error(profiles.UserMessage(err)))
	case errors.Is(err, ErrUnavailable):
		return c.JSON(http.StatusServiceUnavailable, response.Error("Storage is unavailable right now. Nothing was lost: try again."))
	}
	c.Logger().Errorf("captures: %v", err)
	return c.JSON(http.StatusInternalServerError, response.Error("Something went wrong. Please try again."))
}

func idParam(c echo.Context) (uuid.UUID, error) {
	id, err := uuid.Parse(strings.TrimSpace(c.Param("id")))
	if err != nil {
		return uuid.Nil, invalid("invalid id")
	}
	return id, nil
}

func optUUID(s string) *uuid.UUID {
	id, err := uuid.Parse(strings.TrimSpace(s))
	if err != nil {
		return nil
	}
	return &id
}

// load fetches a capture the caller may open: their own, or any when they can review.
func (h *Handler) load(c echo.Context, rc *reqCtx) (*models.Capture, error) {
	id, err := idParam(c)
	if err != nil {
		return nil, err
	}
	cp, err := h.svc.load(rc.db, rc.actor.TenantID, id)
	if err != nil {
		return nil, err
	}
	if cp.CreatedBy != rc.actor.UserID && !rc.canReview {
		return nil, ErrNotFound
	}
	return cp, nil
}

// ---- meta ----

// Meta returns limits, the caller's capabilities and recent event names.
func (h *Handler) Meta(c echo.Context) error {
	rc, err := h.ctx(c)
	if err != nil {
		return unauthorized(c)
	}
	events := []string{}
	clean(rc.db).Model(&models.Capture{}).Where("tenant_id = ? AND event_name <> ''", rc.actor.TenantID).
		Group("event_name").Order("MAX(created_at) DESC").Limit(10).Pluck("event_name", &events)
	can := func(code string) bool { return services.UserHasPermission(clean(rc.db), rc.actor.User, code) }
	return c.JSON(http.StatusOK, response.Success(map[string]interface{}{
		"methods":      []string{MethodForm, MethodCard, MethodVoice, MethodNote},
		"ai_available": h.svc.AIAvailable(),
		"files_ready":  h.svc.Blobs != nil,
		"limits": map[string]interface{}{
			"image_bytes": MaxImageBytes, "audio_bytes": MaxAudioBytes, "audio_seconds": MaxAudioSeconds, "note_chars": maxNoteRunes,
		},
		"audio_retention_hours": 0, // a recording is kept until it is transcribed, rejected or finished by hand
		"voice_available":       h.svc.VoiceAvailable(),
		"uncertain_below":       UncertainBelow,
		"fields":                Fields,
		"recent_events":         events,
		"permissions": map[string]bool{
			"create": can(PermCreate), "review": rc.canReview, "manage": can(profiles.PermManage), "merge": can(profiles.PermMerge), "view_sensitive": rc.actor.CanSeeSensitive,
		},
	}))
}

// ---- create ----

type leadRequest struct {
	ClientKey     string            `json:"client_key"`
	EventName     string            `json:"event_name"`
	TZOffset      int               `json:"tz_offset"`
	Person        map[string]string `json:"person"`  // first_name, last_name, title, email, phone
	Company       map[string]string `json:"company"` // name, website, phone, email, address
	Need          string            `json:"need"`
	Budget        string            `json:"budget"`
	Timeline      string            `json:"timeline"`
	Notes         string            `json:"notes"`
	PersonChoice  EntityChoice      `json:"person_choice"`
	CompanyChoice EntityChoice      `json:"company_choice"`
}

// CreateLead saves the short lead form directly.
func (h *Handler) CreateLead(c echo.Context) error {
	rc, err := h.ctx(c)
	if err != nil {
		return unauthorized(c)
	}
	var req leadRequest
	if err := json.NewDecoder(io.LimitReader(c.Request().Body, 256<<10)).Decode(&req); err != nil {
		return fail(c, rc, invalid("invalid request body"))
	}
	vals := map[string]string{
		"need": req.Need, "budget": req.Budget, "timeline": req.Timeline, "note": req.Notes,
		"person_first_name": req.Person["first_name"], "person_last_name": req.Person["last_name"], "person_title": req.Person["title"],
		"person_email": req.Person["email"], "person_phone": req.Person["phone"],
		"company_name": req.Company["name"], "company_website": req.Company["website"], "company_phone": req.Company["phone"],
		"company_email": req.Company["email"], "company_address": req.Company["address"],
	}
	res, err := h.svc.SubmitForm(rc.db, rc.actor, FormInput{
		ClientKey: req.ClientKey, EventName: req.EventName, TZOffset: req.TZOffset, Values: vals, Person: req.PersonChoice, Company: req.CompanyChoice,
	})
	if err != nil {
		return fail(c, rc, err)
	}
	return c.JSON(http.StatusOK, response.Success(res))
}

// CreateNote stores a typed or dictated note and starts reading it. Like the
// other create calls and Retry it answers 200 with the capture as it now is:
// PROCESSING while a background queue reads it (the client polls Get), or
// already NEEDS_REVIEW or AI_FAILED.
func (h *Handler) CreateNote(c echo.Context) error {
	rc, err := h.ctx(c)
	if err != nil {
		return unauthorized(c)
	}
	var req struct {
		ClientKey string `json:"client_key"`
		EventName string `json:"event_name"`
		Text      string `json:"text"`
		Dictated  bool   `json:"dictated"`
		TZOffset  int    `json:"tz_offset"`
	}
	if err := json.NewDecoder(io.LimitReader(c.Request().Body, 256<<10)).Decode(&req); err != nil {
		return fail(c, rc, invalid("invalid request body"))
	}
	cp, err := h.svc.Submit(rc.db, rc.actor, CreateInput{Method: MethodNote, ClientKey: req.ClientKey, EventName: req.EventName, Text: req.Text, Dictated: req.Dictated, TZOffset: req.TZOffset})
	if err != nil {
		return fail(c, rc, err)
	}
	return c.JSON(http.StatusOK, response.Success(h.svc.View(rc.db, rc.actor, cp, nil, nil)))
}

func (h *Handler) createFile(c echo.Context, method string, max int64) error {
	rc, err := h.ctx(c)
	if err != nil {
		return unauthorized(c)
	}
	c.Request().Body = http.MaxBytesReader(c.Response(), c.Request().Body, max+(1<<20))
	fh, err := c.FormFile("file")
	if err != nil {
		return fail(c, rc, invalid("choose a file to upload"))
	}
	if fh.Size > max {
		return fail(c, rc, invalid("the file is too large (limit %d MB)", max>>20))
	}
	f, err := fh.Open()
	if err != nil {
		return fail(c, rc, invalid("could not read the file"))
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil || int64(len(data)) > max {
		return fail(c, rc, invalid("the file is too large (limit %d MB)", max>>20))
	}
	tz, _ := strconv.Atoi(c.FormValue("tz_offset"))
	cp, err := h.svc.Submit(rc.db, rc.actor, CreateInput{
		Method: method, ClientKey: c.FormValue("client_key"), EventName: c.FormValue("event_name"),
		Data: data, DeclaredMIME: fh.Header.Get("Content-Type"), TZOffset: tz,
	})
	if err != nil {
		return fail(c, rc, err)
	}
	return c.JSON(http.StatusOK, response.Success(h.svc.View(rc.db, rc.actor, cp, nil, nil)))
}

// CreateCard stores a card photo and starts reading it.
func (h *Handler) CreateCard(c echo.Context) error { return h.createFile(c, MethodCard, MaxImageBytes) }

// CreateVoice stores a voice debrief and starts transcribing and reading it.
func (h *Handler) CreateVoice(c echo.Context) error {
	return h.createFile(c, MethodVoice, MaxAudioBytes)
}

// ---- inbox ----

// List returns the review inbox.
func (h *Handler) List(c echo.Context) error {
	rc, err := h.ctx(c)
	if err != nil {
		return unauthorized(c)
	}
	page, _ := strconv.Atoi(c.QueryParam("page"))
	size, _ := strconv.Atoi(c.QueryParam("page_size"))
	items, total, err := h.svc.List(rc.db, rc.actor, ListInput{Status: c.QueryParam("status"), Mine: c.QueryParam("mine") == "1", Page: page, PageSize: size})
	if err != nil {
		return fail(c, rc, err)
	}
	return c.JSON(http.StatusOK, response.Success(map[string]interface{}{"items": items, "total": total, "page": max(page, 1), "page_size": len(items)}))
}

// Count returns the inbox badge number.
func (h *Handler) Count(c echo.Context) error {
	rc, err := h.ctx(c)
	if err != nil {
		return unauthorized(c)
	}
	n, err := h.svc.Count(rc.db, rc.actor)
	if err != nil {
		return fail(c, rc, err)
	}
	return c.JSON(http.StatusOK, response.Success(map[string]interface{}{"open": n}))
}

// Get returns one capture for review.
func (h *Handler) Get(c echo.Context) error {
	rc, err := h.ctx(c)
	if err != nil {
		return unauthorized(c)
	}
	h.svc.reapStale(rc.db, rc.actor.TenantID) // before the load, so the answer shows the result
	cp, err := h.load(c, rc)
	if err != nil {
		return fail(c, rc, err)
	}
	return c.JSON(http.StatusOK, response.Success(h.svc.View(rc.db, rc.actor, cp, optUUID(c.QueryParam("person_id")), optUUID(c.QueryParam("company_id")))))
}

// Image streams a card photo to a user who may read the capture's raw content.
func (h *Handler) Image(c echo.Context) error {
	rc, err := h.ctx(c)
	if err != nil {
		return unauthorized(c)
	}
	cp, err := h.load(c, rc)
	if err != nil {
		return fail(c, rc, err)
	}
	data, mime, err := h.svc.Media(rc.db, rc.actor, cp, MediaImage)
	if err != nil {
		return fail(c, rc, err)
	}
	c.Response().Header().Set("Cache-Control", "private, no-store")
	c.Response().Header().Set("X-Content-Type-Options", "nosniff")
	return c.Blob(http.StatusOK, mime, data)
}

// Audio streams the recording of a voice capture whose transcription failed, to
// a user who may read the capture's raw content.
func (h *Handler) Audio(c echo.Context) error {
	rc, err := h.ctx(c)
	if err != nil {
		return unauthorized(c)
	}
	cp, err := h.load(c, rc)
	if err != nil {
		return fail(c, rc, err)
	}
	data, mime, err := h.svc.Media(rc.db, rc.actor, cp, MediaAudio)
	if err != nil {
		return fail(c, rc, err)
	}
	c.Response().Header().Set("Cache-Control", "private, no-store")
	c.Response().Header().Set("X-Content-Type-Options", "nosniff")
	return c.Blob(http.StatusOK, mime, data)
}

// Transcript stores a transcript typed by the user for a recording the AI could not read.
func (h *Handler) Transcript(c echo.Context) error {
	rc, cp, err := h.writable(c)
	if err != nil {
		if rc == nil {
			return unauthorized(c)
		}
		return fail(c, rc, err)
	}
	var body struct {
		Text string `json:"text"`
	}
	if err := json.NewDecoder(io.LimitReader(c.Request().Body, 256<<10)).Decode(&body); err != nil {
		return fail(c, rc, invalid("invalid request body"))
	}
	out, err := h.svc.SetTranscript(rc.db, rc.actor, cp.ID, body.Text)
	if err != nil {
		return fail(c, rc, err)
	}
	return c.JSON(http.StatusOK, response.Success(h.svc.View(rc.db, rc.actor, out, nil, nil)))
}

// SaveDraft stores review edits.
func (h *Handler) SaveDraft(c echo.Context) error {
	rc, cp, err := h.writable(c)
	if err != nil {
		return fail(c, rc, err)
	}
	var d Draft
	if err := json.NewDecoder(io.LimitReader(c.Request().Body, 256<<10)).Decode(&d); err != nil {
		return fail(c, rc, invalid("invalid request body"))
	}
	if err := h.svc.SaveDraft(rc.db, rc.actor, cp.ID, d); err != nil {
		return fail(c, rc, err)
	}
	return c.JSON(http.StatusOK, response.Success(map[string]bool{"saved": true}))
}

// writable loads a capture for an action that changes it; the actor must be able to read its raw content.
func (h *Handler) writable(c echo.Context) (*reqCtx, *models.Capture, error) {
	rc, err := h.ctx(c)
	if err != nil {
		return nil, nil, errors.New("missing user context")
	}
	cp, err := h.load(c, rc)
	if err != nil {
		return rc, nil, err
	}
	// A repeated tap on a finished capture is answered from the stored result, which
	// holds only identifiers, so its owner may repeat it after review.
	done := (cp.Status == StatusConfirmed || cp.Status == StatusRejected) && cp.CreatedBy == rc.actor.UserID
	if !RawVisible(rc.actor, cp) && !done {
		return rc, nil, ErrForbidden
	}
	return rc, cp, nil
}

// Confirm saves a reviewed capture to the profiles.
func (h *Handler) Confirm(c echo.Context) error {
	rc, cp, err := h.writable(c)
	if err != nil {
		if rc == nil {
			return unauthorized(c)
		}
		return fail(c, rc, err)
	}
	var d Draft
	if body := io.LimitReader(c.Request().Body, 256<<10); c.Request().ContentLength != 0 {
		if err := json.NewDecoder(body).Decode(&d); err != nil && !errors.Is(err, io.EOF) {
			return fail(c, rc, invalid("invalid request body"))
		}
	}
	res, err := h.svc.Confirm(rc.db, rc.actor, cp.ID, d)
	if err != nil {
		return fail(c, rc, err)
	}
	return c.JSON(http.StatusOK, response.Success(res))
}

// Reject discards a capture.
func (h *Handler) Reject(c echo.Context) error {
	rc, cp, err := h.writable(c)
	if err != nil {
		if rc == nil {
			return unauthorized(c)
		}
		return fail(c, rc, err)
	}
	if err := h.svc.Reject(rc.db, rc.actor, cp.ID); err != nil {
		return fail(c, rc, err)
	}
	return c.JSON(http.StatusOK, response.Success(map[string]bool{"rejected": true}))
}

// Retry starts the AI again on a failed capture.
func (h *Handler) Retry(c echo.Context) error {
	rc, cp, err := h.writable(c)
	if err != nil {
		if rc == nil {
			return unauthorized(c)
		}
		return fail(c, rc, err)
	}
	out, err := h.svc.Retry(rc.db, rc.actor, cp.ID)
	if err != nil {
		return fail(c, rc, err)
	}
	return c.JSON(http.StatusOK, response.Success(h.svc.View(rc.db, rc.actor, out, nil, nil)))
}

// Signals lists confirmed signals for a person or company.
func (h *Handler) Signals(c echo.Context) error {
	rc, err := h.ctx(c)
	if err != nil {
		return unauthorized(c)
	}
	out, err := h.svc.Signals(rc.db, rc.actor, optUUID(c.QueryParam("contact_id")), optUUID(c.QueryParam("account_id")))
	if err != nil {
		return fail(c, rc, err)
	}
	return c.JSON(http.StatusOK, response.Success(out))
}
