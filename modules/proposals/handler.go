package proposals

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"backend/models"
	"backend/modules/profiles"
	"backend/pkg/response"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

// PermInbox is the route permission for the proposal endpoints. For now it is
// documents.read, like the other AI routes. Approving, denying and editing
// also need the permission of the proposal type's hook, and List and Get show
// only types whose hook permission the user holds.
const PermInbox = "documents.read"

// View is the JSON shape of a proposal for the review UI. Content, Edited and
// Evidence are real JSON, not strings. The fingerprint is never sent.
type View struct {
	ID               uuid.UUID       `json:"id"`
	Type             string          `json:"type"`
	Status           string          `json:"status"`
	Feature          string          `json:"feature"`
	RunID            *uuid.UUID      `json:"run_id"`
	SubjectKind      string          `json:"subject_kind"`
	SubjectID        *uuid.UUID      `json:"subject_id"`
	SubjectName      string          `json:"subject_name"` // "" when unknown or the viewer may not see profiles
	Summary          string          `json:"summary"`
	Evidence         []Evidence      `json:"evidence"`
	Confidence       float64         `json:"confidence"`
	Band             string          `json:"band"`
	ConfidenceReason string          `json:"confidence_reason"`
	Warnings         []string        `json:"warnings"`
	Content          json.RawMessage `json:"content"`
	Edited           json.RawMessage `json:"edited,omitempty"`
	EditedBy         *uuid.UUID      `json:"edited_by"`
	EditedAt         *time.Time      `json:"edited_at"`
	Model            string          `json:"model"`
	DecidedBy        *uuid.UUID      `json:"decided_by"`
	DecidedAt        *time.Time      `json:"decided_at"`
	Reason           string          `json:"reason"`
	CreatedAt        time.Time       `json:"created_at"`
	UpdatedAt        time.Time       `json:"updated_at"`
}

// ToView converts a stored proposal to its API shape.
func ToView(p models.Proposal) View {
	content := json.RawMessage("null")
	if !isEmptyJSON(json.RawMessage(p.Content)) {
		content = json.RawMessage(p.Content)
	}
	var edited json.RawMessage
	if hasEdit(&p) {
		edited = json.RawMessage(p.Edited)
	}
	evidence := decodeEvidence(p.Evidence)
	if evidence == nil {
		evidence = []Evidence{}
	}
	band := p.Band
	if band == "" {
		band = Band(p.Confidence)
	}
	return View{
		ID: p.ID, Type: p.Type, Status: p.Status, Feature: p.Feature, RunID: p.RunID,
		SubjectKind: p.SubjectKind, SubjectID: p.SubjectID, Summary: p.Summary, Evidence: evidence,
		Confidence: p.Confidence, Band: band, ConfidenceReason: p.ConfidenceReason, Warnings: decodeWarnings(p.Warnings),
		Content: content, Edited: edited, EditedBy: p.EditedBy, EditedAt: p.EditedAt, Model: p.Model,
		DecidedBy: p.DecidedBy, DecidedAt: p.DecidedAt, Reason: p.Reason,
		CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
	}
}

// Handler serves /proposals. Route middleware checks PermInbox; the hook's
// permission is checked by the Service.
type Handler struct{ svc *Service }

// NewHandler returns the proposals HTTP handler.
func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

func actorFrom(c echo.Context) (profiles.Actor, *gorm.DB, error) {
	tenantID, _ := c.Get("tenantID").(string)
	db, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantID == "" {
		return profiles.Actor{}, nil, errors.New("missing tenant context")
	}
	user, _ := c.Get("user").(*models.User)
	uidStr, _ := c.Get("user_id").(string)
	uid, err := uuid.Parse(uidStr)
	if err != nil || user == nil {
		return profiles.Actor{}, nil, errors.New("missing user context")
	}
	return profiles.Actor{UserID: uid, TenantID: tenantID, User: user}, db, nil
}

func fail(c echo.Context, err error) error {
	switch {
	case errors.Is(err, ErrNotFound):
		return c.JSON(http.StatusNotFound, response.Error("Not found"))
	case errors.Is(err, ErrForbidden):
		return c.JSON(http.StatusForbidden, response.Error(ErrForbidden.Error()))
	case errors.Is(err, ErrNotPending):
		return c.JSON(http.StatusConflict, response.Error(ErrNotPending.Error()))
	case errors.Is(err, ErrNoHook):
		return c.JSON(http.StatusConflict, response.Error(ErrNoHook.Error()))
	case errors.Is(err, ErrInvalid):
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	case errors.Is(err, profiles.ErrInvalid):
		return c.JSON(http.StatusBadRequest, response.Error(profiles.UserMessage(err)))
	case errors.Is(err, profiles.ErrConflict):
		return c.JSON(http.StatusConflict, response.Error(profiles.UserMessage(err)))
	}
	c.Logger().Errorf("proposals: %v", err)
	return c.JSON(http.StatusInternalServerError, response.Error("Something went wrong. Please try again."))
}

func unauthorized(c echo.Context) error {
	return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
}

func idParam(c echo.Context) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param("id"))
	return id, err == nil
}

func optionalUUID(c echo.Context, name string) (*uuid.UUID, bool) {
	v := strings.TrimSpace(c.QueryParam(name))
	if v == "" {
		return nil, true
	}
	id, err := uuid.Parse(v)
	if err != nil {
		return nil, false
	}
	return &id, true
}

// decisionBody is the request body of edit, approve and deny.
type decisionBody struct {
	Edited json.RawMessage `json:"edited"`
	Reason string          `json:"reason"`
}

func readBody(c echo.Context) (decisionBody, error) {
	var b decisionBody
	err := json.NewDecoder(io.LimitReader(c.Request().Body, MaxContentBytes+4096)).Decode(&b)
	if errors.Is(err, io.EOF) {
		return b, nil
	}
	return b, err
}

// List handles GET /proposals?status=&type=&feature=&subject_kind=&subject_id=&run_id=&limit=&offset=
func (h *Handler) List(c echo.Context) error {
	actor, db, err := actorFrom(c)
	if err != nil {
		return unauthorized(c)
	}
	f := ListFilter{
		Status: c.QueryParam("status"), Type: c.QueryParam("type"), Feature: c.QueryParam("feature"),
		SubjectKind: c.QueryParam("subject_kind"),
	}
	var ok bool
	if f.SubjectID, ok = optionalUUID(c, "subject_id"); !ok {
		return c.JSON(http.StatusBadRequest, response.Error("subject_id is not valid"))
	}
	if f.RunID, ok = optionalUUID(c, "run_id"); !ok {
		return c.JSON(http.StatusBadRequest, response.Error("run_id is not valid"))
	}
	f.Limit, _ = strconv.Atoi(c.QueryParam("limit"))
	f.Offset, _ = strconv.Atoi(c.QueryParam("offset"))
	rows, total, err := h.svc.List(db, actor, f)
	if err != nil {
		return fail(c, err)
	}
	items := make([]View, 0, len(rows))
	for _, p := range rows {
		items = append(items, ToView(p))
	}
	h.svc.nameSubjects(db, actor, items)
	return c.JSON(http.StatusOK, response.Success(map[string]interface{}{"items": items, "total": total}))
}

// Get handles GET /proposals/:id.
func (h *Handler) Get(c echo.Context) error {
	actor, db, err := actorFrom(c)
	if err != nil {
		return unauthorized(c)
	}
	id, ok := idParam(c)
	if !ok {
		return fail(c, ErrNotFound)
	}
	p, err := h.svc.Get(db, actor, id)
	if err != nil {
		return fail(c, err)
	}
	return h.one(c, db, actor, *p)
}

// one writes a single proposal with its subject name.
func (h *Handler) one(c echo.Context, db *gorm.DB, actor profiles.Actor, p models.Proposal) error {
	views := []View{ToView(p)}
	h.svc.nameSubjects(db, actor, views)
	return c.JSON(http.StatusOK, response.Success(views[0]))
}

// SaveEdit handles PUT /proposals/:id with {"edited": {...}}. A null or
// missing edited value clears the edit.
func (h *Handler) SaveEdit(c echo.Context) error {
	actor, db, err := actorFrom(c)
	if err != nil {
		return unauthorized(c)
	}
	id, ok := idParam(c)
	if !ok {
		return fail(c, ErrNotFound)
	}
	body, err := readBody(c)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("The request body is not valid JSON."))
	}
	if err := h.svc.SaveEdit(db, actor, id, body.Edited); err != nil {
		return fail(c, err)
	}
	p, err := h.svc.Get(db, actor, id)
	if err != nil {
		return fail(c, err)
	}
	return h.one(c, db, actor, *p)
}

// Approve handles POST /proposals/:id/approve with optional {"edited", "reason"}.
func (h *Handler) Approve(c echo.Context) error {
	actor, db, err := actorFrom(c)
	if err != nil {
		return unauthorized(c)
	}
	id, ok := idParam(c)
	if !ok {
		return fail(c, ErrNotFound)
	}
	body, err := readBody(c)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("The request body is not valid JSON."))
	}
	p, err := h.svc.Approve(db, actor, id, body.Edited, body.Reason)
	if err != nil {
		return fail(c, err)
	}
	return h.one(c, db, actor, *p)
}

// Deny handles POST /proposals/:id/deny, which deletes the proposal.
func (h *Handler) Deny(c echo.Context) error {
	actor, db, err := actorFrom(c)
	if err != nil {
		return unauthorized(c)
	}
	id, ok := idParam(c)
	if !ok {
		return fail(c, ErrNotFound)
	}
	body, err := readBody(c)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error("The request body is not valid JSON."))
	}
	p, err := h.svc.Deny(db, actor, id, body.Reason)
	if err != nil {
		return fail(c, err)
	}
	return h.one(c, db, actor, *p)
}
