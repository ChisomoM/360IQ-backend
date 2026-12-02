package deals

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
	"backend/services"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

// Handler serves /deals. Route middleware checks deals.view, deals.manage,
// deals.configure and profiles.view; scope, value masking and gate overrides
// are decided here and in the service.
type Handler struct{}

// NewHandler returns the deals HTTP handler.
func NewHandler() *Handler { return &Handler{} }

func (h *Handler) ctx(c echo.Context) (Actor, *gorm.DB, error) {
	tenantID, _ := c.Get("tenantID").(string)
	db, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantID == "" {
		return Actor{}, nil, errors.New("missing tenant context")
	}
	user, _ := c.Get("user").(*models.User)
	s, _ := c.Get("user_id").(string)
	uid, err := uuid.Parse(s)
	if err != nil || user == nil {
		return Actor{}, nil, errors.New("missing user context")
	}
	pa := profiles.Actor{UserID: uid, TenantID: tenantID, User: user,
		CanSeeSensitive: services.UserHasPermission(clean(db), user, profiles.PermViewSensitive)}
	return ActorFor(db, pa), db, nil
}

func fail(c echo.Context, err error) error {
	var gate *GateError
	var dup *DuplicateCaptureError
	switch {
	case errors.As(err, &dup):
		return c.JSON(http.StatusConflict, response.ErrorWithData("This lead already has an open deal, "+dup.Reference+".", map[string]string{
			"code": "DEAL_EXISTS_FOR_CAPTURE", "deal_id": dup.DealID.String(), "reference": dup.Reference,
		}))
	case errors.Is(err, ErrHasContract):
		return c.JSON(http.StatusConflict, response.ErrorWithData("A won deal with a contract cannot be deleted.", map[string]string{"code": "DEAL_HAS_CONTRACT"}))
	case errors.As(err, &gate):
		return c.JSON(http.StatusUnprocessableEntity, response.ErrorWithData(gate.Error(), map[string]interface{}{
			"code":         "GATE_BLOCKED",
			"stage":        map[string]string{"id": gate.StageID.String(), "name": gate.StageName},
			"missing":      missingFields(gate.Missing),
			"can_override": gate.CanOverride,
			"locked":       gate.Locked,
		}))
	case errors.Is(err, ErrNotFound):
		return c.JSON(http.StatusNotFound, response.Error("Not found"))
	case errors.Is(err, ErrForbidden):
		return c.JSON(http.StatusForbidden, response.Error(capitalize(UserMessage(err))))
	case errors.Is(err, ErrInvalid):
		return c.JSON(http.StatusBadRequest, response.Error(capitalize(UserMessage(err))))
	case errors.Is(err, ErrConflict):
		return c.JSON(http.StatusConflict, response.Error(capitalize(UserMessage(err))))
	}
	c.Logger().Errorf("deals: %v", err)
	return c.JSON(http.StatusInternalServerError, response.Error("Something went wrong. Please try again."))
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	r := []rune(s)
	if r[0] >= 'a' && r[0] <= 'z' {
		r[0] = r[0] - 'a' + 'A'
	}
	out := string(r)
	if !strings.HasSuffix(out, ".") {
		out += "."
	}
	return out
}

func unauthorized(c echo.Context) error {
	return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
}

// auditRequest names the action for the audit middleware, which writes one row
// per change. Details hold ids and field names, never values.
func auditRequest(c echo.Context, action string, id uuid.UUID, details map[string]interface{}) {
	b, _ := json.Marshal(details)
	c.Set("audit_action", action)
	c.Set("audit_resource", "deals")
	c.Set("audit_resource_id", id.String())
	c.Set("audit_details", string(b))
}

func param(c echo.Context, name string) (uuid.UUID, error) {
	id, err := uuid.Parse(strings.TrimSpace(c.Param(name)))
	if err != nil {
		return uuid.Nil, invalid("invalid id")
	}
	return id, nil
}

func readBody(c echo.Context) (map[string]json.RawMessage, error) {
	raw := map[string]json.RawMessage{}
	if err := json.NewDecoder(io.LimitReader(c.Request().Body, 64<<10)).Decode(&raw); err != nil {
		return nil, invalid("invalid request body")
	}
	return raw, nil
}

func decode(c echo.Context, v interface{}) error {
	if err := json.NewDecoder(io.LimitReader(c.Request().Body, 64<<10)).Decode(v); err != nil {
		return invalid("invalid request body")
	}
	return nil
}

func isNull(r json.RawMessage) bool { return strings.TrimSpace(string(r)) == "null" }

func rawString(r json.RawMessage, field string) (string, error) {
	if isNull(r) {
		return "", nil
	}
	var s string
	if err := json.Unmarshal(r, &s); err != nil {
		return "", invalid("%s must be text", field)
	}
	return s, nil
}

func parseDay(s string) (*time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, nil
	}
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		return nil, invalid("dates are written YYYY-MM-DD")
	}
	return &t, nil
}

func rawDate(r json.RawMessage, field string) (DateField, error) {
	s, err := rawString(r, field)
	if err != nil {
		return DateField{}, err
	}
	t, err := parseDay(s)
	return DateField{Set: true, Value: t}, err
}

func rawID(r json.RawMessage, field string) (*uuid.UUID, error) {
	s, err := rawString(r, field)
	if err != nil || strings.TrimSpace(s) == "" {
		return nil, err
	}
	id, err := uuid.Parse(strings.TrimSpace(s))
	if err != nil {
		return nil, invalid("invalid %s", field)
	}
	return &id, nil
}

// parsePatch reads the editable deal fields of a request body.
func parsePatch(raw map[string]json.RawMessage) (Patch, error) {
	var p Patch
	for k, v := range raw {
		switch k {
		case "title", "next_step", "lead_source", "loss_note", "currency", "external_ref":
			s, err := rawString(v, k)
			if err != nil {
				return p, err
			}
			switch k {
			case "title":
				p.Title = &s
			case "next_step":
				p.NextStep = &s
			case "lead_source":
				p.LeadSource = &s
			case "loss_note":
				p.LossNote = &s
			case "currency":
				p.Currency = &s
			case "external_ref":
				p.ExternalRef = &s
			}
		case "owner_id":
			id, err := rawID(v, k)
			if err != nil {
				return p, err
			}
			if id == nil {
				return p, invalid("a deal always has an owner")
			}
			p.OwnerID = id
		case "amount":
			p.AmountSet = true
			if !isNull(v) {
				var f float64
				if err := json.Unmarshal(v, &f); err != nil {
					return p, invalid("the value must be a number")
				}
				p.Amount = &f
			}
		case "expected_close_date", "close_date", "next_step_date":
			d, err := rawDate(v, k)
			if err != nil {
				return p, err
			}
			switch k {
			case "expected_close_date":
				p.Expected = d
			case "close_date":
				p.CloseDate = d
			case "next_step_date":
				p.NextStepDate = d
			}
		case "competitors":
			list := []string{}
			if !isNull(v) {
				if err := json.Unmarshal(v, &list); err != nil {
					return p, invalid("competitors must be a list of names")
				}
			}
			p.Competitors = &list
		case "loss_reason_id":
			id, err := rawID(v, k)
			if err != nil {
				return p, err
			}
			p.LossReasonSet, p.LossReasonID = true, id
		}
	}
	return p, nil
}

// respond answers a change with the deal as it is now.
func respond(c echo.Context, db *gorm.DB, a Actor, id uuid.UUID, status int) error {
	v, err := Get(db, a, id)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(status, response.Success(v))
}

// Meta returns stages, loss reasons, currencies and the caller's capabilities.
func (h *Handler) Meta(c echo.Context) error {
	a, db, err := h.ctx(c)
	if err != nil {
		return unauthorized(c)
	}
	m, err := GetMeta(db, a, false)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.Success(m))
}

// Settings returns the full configuration: archived reasons and every rate.
func (h *Handler) Settings(c echo.Context) error {
	a, db, err := h.ctx(c)
	if err != nil {
		return unauthorized(c)
	}
	m, err := GetMeta(db, a, true)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.Success(m))
}

func parseFilter(c echo.Context, a Actor) (Filter, error) {
	f := Filter{Query: c.QueryParam("q"), Status: strings.TrimSpace(c.QueryParam("status")), Currency: strings.TrimSpace(c.QueryParam("currency")),
		Sort: strings.TrimSpace(c.QueryParam("sort")), Overdue: c.QueryParam("overdue") == "1", Stuck: c.QueryParam("stuck") == "1"}
	f.Page, _ = strconv.Atoi(c.QueryParam("page"))
	f.PageSize, _ = strconv.Atoi(c.QueryParam("page_size"))
	if v := strings.TrimSpace(c.QueryParam("stage_id")); v != "" {
		for _, s := range strings.Split(v, ",") {
			id, err := uuid.Parse(strings.TrimSpace(s))
			if err != nil {
				return f, invalid("invalid stage")
			}
			f.StageIDs = append(f.StageIDs, id)
		}
	}
	if v := strings.TrimSpace(c.QueryParam("owner_id")); v != "" {
		if v == "me" {
			id := a.UserID
			f.OwnerID = &id
		} else {
			id, err := uuid.Parse(v)
			if err != nil {
				return f, invalid("invalid owner")
			}
			f.OwnerID = &id
		}
	}
	if v := strings.TrimSpace(c.QueryParam("company_id")); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			return f, invalid("invalid company")
		}
		f.CompanyID = &id
	}
	for _, p := range []struct {
		name string
		dst  **float64
	}{{"min_value", &f.MinValue}, {"max_value", &f.MaxValue}} {
		if v := strings.TrimSpace(c.QueryParam(p.name)); v != "" {
			n, err := strconv.ParseFloat(v, 64)
			if err != nil || n < 0 {
				return f, invalid("the value range must be numbers")
			}
			*p.dst = &n
		}
	}
	for _, p := range []struct {
		name string
		dst  **time.Time
	}{{"close_from", &f.CloseFrom}, {"close_to", &f.CloseTo}, {"next_step_to", &f.NextStepTo}} {
		t, err := parseDay(c.QueryParam(p.name))
		if err != nil {
			return f, err
		}
		*p.dst = t
	}
	return f, nil
}

// List returns a page of deals. See docs/DEALS_API.md for the filters.
func (h *Handler) List(c echo.Context) error {
	a, db, err := h.ctx(c)
	if err != nil {
		return unauthorized(c)
	}
	f, err := parseFilter(c, a)
	if err != nil {
		return fail(c, err)
	}
	p, err := List(db, a, f)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.Success(p))
}

// Summary returns counts and approximate totals for the same filters as List.
func (h *Handler) Summary(c echo.Context) error {
	a, db, err := h.ctx(c)
	if err != nil {
		return unauthorized(c)
	}
	f, err := parseFilter(c, a)
	if err != nil {
		return fail(c, err)
	}
	s, err := Summary(db, a, f)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.Success(s))
}

// Create makes a deal.
func (h *Handler) Create(c echo.Context) error {
	a, db, err := h.ctx(c)
	if err != nil {
		return unauthorized(c)
	}
	raw, err := readBody(c)
	if err != nil {
		return fail(c, err)
	}
	in := CreateInput{}
	if in.Patch, err = parsePatch(raw); err != nil {
		return fail(c, err)
	}
	in.Patch.Title = nil
	if v, ok := raw["title"]; ok {
		if in.Title, err = rawString(v, "title"); err != nil {
			return fail(c, err)
		}
	}
	if v, ok := raw["source"]; ok {
		if in.Source, err = rawString(v, "source"); err != nil {
			return fail(c, err)
		}
	}
	if v, ok := raw["client_key"]; ok {
		if in.ClientKey, err = rawString(v, "client_key"); err != nil {
			return fail(c, err)
		}
	}
	if v, ok := raw["allow_duplicate"]; ok && !isNull(v) {
		if err := json.Unmarshal(v, &in.AllowDuplicate); err != nil {
			return fail(c, invalid("allow_duplicate is true or false"))
		}
	}
	for name, dst := range map[string]**uuid.UUID{"company_id": &in.CompanyID, "capture_id": &in.CaptureID, "stage_id": &in.StageID, "main_contact_id": &in.MainContactID} {
		if v, ok := raw[name]; ok {
			if *dst, err = rawID(v, name); err != nil {
				return fail(c, err)
			}
		}
	}
	if v, ok := raw["committee"]; ok && !isNull(v) {
		var list []struct {
			ContactID string `json:"contact_id"`
			Role      string `json:"role"`
		}
		if err := json.Unmarshal(v, &list); err != nil {
			return fail(c, invalid("invalid committee"))
		}
		for _, m := range list {
			id, err := uuid.Parse(strings.TrimSpace(m.ContactID))
			if err != nil {
				return fail(c, invalid("invalid person"))
			}
			in.Committee = append(in.Committee, CommitteeInput{ContactID: id, Role: m.Role})
		}
	}
	d, existed, err := Create(db, a, in)
	if err != nil {
		return fail(c, err)
	}
	if existed {
		// a retry of a create that already worked: same deal, nothing new to audit
		return respond(c, db, a, d.ID, http.StatusOK)
	}
	auditRequest(c, "DEAL_CREATE", d.ID, map[string]interface{}{
		"reference": d.Reference, "account_id": d.AccountID.String(), "stage_id": d.StageID.String(), "source": d.Source,
		"capture_id": idStr(d.LeadCaptureID), "committee": len(in.Committee),
	})
	return respond(c, db, a, d.ID, http.StatusCreated)
}

// Get returns one deal with everything its screen shows. Opening it is audited.
func (h *Handler) Get(c echo.Context) error {
	a, db, err := h.ctx(c)
	if err != nil {
		return unauthorized(c)
	}
	id, err := param(c, "id")
	if err != nil {
		return fail(c, err)
	}
	v, err := Get(db, a, id)
	if err != nil {
		return fail(c, err)
	}
	if c.QueryParam("poll") != "1" {
		// GET requests are not logged by the audit middleware, so a view is recorded here
		_ = audit(db, a, "DEAL_VIEW", id, nil)
	}
	return c.JSON(http.StatusOK, response.Success(v))
}

// Update edits a deal's fields.
func (h *Handler) Update(c echo.Context) error {
	a, db, err := h.ctx(c)
	if err != nil {
		return unauthorized(c)
	}
	id, err := param(c, "id")
	if err != nil {
		return fail(c, err)
	}
	raw, err := readBody(c)
	if err != nil {
		return fail(c, err)
	}
	p, err := parsePatch(raw)
	if err != nil {
		return fail(c, err)
	}
	changed, err := Update(db, a, id, p)
	if err != nil {
		return fail(c, err)
	}
	auditRequest(c, "DEAL_UPDATE", id, map[string]interface{}{"fields": changed})
	return respond(c, db, a, id, http.StatusOK)
}

// Delete removes a deal.
func (h *Handler) Delete(c echo.Context) error {
	a, db, err := h.ctx(c)
	if err != nil {
		return unauthorized(c)
	}
	id, err := param(c, "id")
	if err != nil {
		return fail(c, err)
	}
	if err := Delete(db, a, id); err != nil {
		return fail(c, err)
	}
	auditRequest(c, "DEAL_DELETE", id, nil)
	return c.JSON(http.StatusOK, response.Success(map[string]bool{"ok": true}))
}

// Move moves a deal to a stage through its gate.
func (h *Handler) Move(c echo.Context) error {
	a, db, err := h.ctx(c)
	if err != nil {
		return unauthorized(c)
	}
	id, err := param(c, "id")
	if err != nil {
		return fail(c, err)
	}
	raw, err := readBody(c)
	if err != nil {
		return fail(c, err)
	}
	in := MoveInput{}
	stageID, err := rawID(raw["stage_id"], "stage")
	if err != nil || stageID == nil {
		return fail(c, invalid("choose the stage to move to"))
	}
	in.StageID = *stageID
	if v, ok := raw["from_stage_id"]; ok {
		if in.FromStageID, err = rawID(v, "from_stage_id"); err != nil {
			return fail(c, err)
		}
	}
	if v, ok := raw["fields"]; ok && !isNull(v) {
		fields := map[string]json.RawMessage{}
		if err := json.Unmarshal(v, &fields); err != nil {
			return fail(c, invalid("invalid fields"))
		}
		if in.Patch, err = parsePatch(fields); err != nil {
			return fail(c, err)
		}
	}
	if v, ok := raw["override_reason"]; ok {
		if in.OverrideReason, err = rawString(v, "override_reason"); err != nil {
			return fail(c, err)
		}
	}
	res, err := Move(db, a, id, in)
	var changed *StageChangedError
	if errors.As(err, &changed) {
		cur, gerr := Get(db, a, id)
		if gerr != nil {
			return fail(c, gerr)
		}
		return c.JSON(http.StatusConflict, response.ErrorWithData("This deal was moved by someone else. Check where it is now and try again.", map[string]interface{}{
			"code": "STAGE_CHANGED", "deal": cur,
		}))
	}
	if err != nil {
		return fail(c, err)
	}
	auditRequest(c, "DEAL_MOVE", id, map[string]interface{}{
		"change_id": res.ChangeID.String(), "to_stage": in.StageID.String(), "override": res.Override, "fields": res.Fields,
	})
	return respond(c, db, a, id, http.StatusOK)
}

func (h *Handler) contact(c echo.Context, action string, fn func(a Actor, db *gorm.DB, id, contactID uuid.UUID, in ContactInput) error, fromPath bool) error {
	a, db, err := h.ctx(c)
	if err != nil {
		return unauthorized(c)
	}
	id, err := param(c, "id")
	if err != nil {
		return fail(c, err)
	}
	var req struct {
		ContactID string  `json:"contact_id"`
		Role      *string `json:"role"`
		IsMain    *bool   `json:"is_main"`
	}
	if c.Request().Method != http.MethodDelete {
		if err := decode(c, &req); err != nil {
			return fail(c, err)
		}
	}
	var contactID uuid.UUID
	if fromPath {
		if contactID, err = param(c, "contactId"); err != nil {
			return fail(c, err)
		}
	} else if contactID, err = uuid.Parse(strings.TrimSpace(req.ContactID)); err != nil {
		return fail(c, invalid("choose a person"))
	}
	if err := fn(a, db, id, contactID, ContactInput{Role: req.Role, IsMain: req.IsMain}); err != nil {
		return fail(c, err)
	}
	details := map[string]interface{}{"contact_id": contactID.String()}
	if req.Role != nil {
		details["role"] = *req.Role
	}
	if req.IsMain != nil {
		details["is_main"] = *req.IsMain
	}
	auditRequest(c, action, id, details)
	return respond(c, db, a, id, http.StatusOK)
}

// AddContact puts a person on the buying committee.
func (h *Handler) AddContact(c echo.Context) error {
	return h.contact(c, "DEAL_CONTACT_ADD", func(a Actor, db *gorm.DB, id, cid uuid.UUID, in ContactInput) error {
		return AddContact(db, a, id, cid, in)
	}, false)
}

// UpdateContact changes a member's role or main flag.
func (h *Handler) UpdateContact(c echo.Context) error {
	return h.contact(c, "DEAL_CONTACT_UPDATE", func(a Actor, db *gorm.DB, id, cid uuid.UUID, in ContactInput) error {
		return UpdateContact(db, a, id, cid, in)
	}, true)
}

// RemoveContact takes a person off the buying committee.
func (h *Handler) RemoveContact(c echo.Context) error {
	return h.contact(c, "DEAL_CONTACT_REMOVE", func(a Actor, db *gorm.DB, id, cid uuid.UUID, _ ContactInput) error {
		return RemoveContact(db, a, id, cid)
	}, true)
}

// Timeline returns the deal's timeline, newest first.
func (h *Handler) Timeline(c echo.Context) error {
	a, db, err := h.ctx(c)
	if err != nil {
		return unauthorized(c)
	}
	id, err := param(c, "id")
	if err != nil {
		return fail(c, err)
	}
	if _, err := Load(db, a, id); err != nil {
		return fail(c, err)
	}
	page, _ := strconv.Atoi(c.QueryParam("page"))
	size, _ := strconv.Atoi(c.QueryParam("page_size"))
	p, err := profiles.DealTimeline(db, a.Actor, id, page, size)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.Success(p))
}

// AddNote adds a note, call, meeting or email to the deal's timeline.
func (h *Handler) AddNote(c echo.Context) error {
	a, db, err := h.ctx(c)
	if err != nil {
		return unauthorized(c)
	}
	id, err := param(c, "id")
	if err != nil {
		return fail(c, err)
	}
	var req struct {
		Kind       string `json:"kind"`
		Summary    string `json:"summary"`
		OccurredAt string `json:"occurred_at"`
		ContactID  string `json:"contact_id"`
	}
	if err := decode(c, &req); err != nil {
		return fail(c, err)
	}
	in := NoteInput{Kind: req.Kind, Summary: req.Summary}
	if s := strings.TrimSpace(req.OccurredAt); s != "" {
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			d, derr := parseDay(s)
			if derr != nil || d == nil {
				return fail(c, invalid("invalid date"))
			}
			t = *d
		}
		in.OccurredAt = t
	}
	if s := strings.TrimSpace(req.ContactID); s != "" {
		cid, err := uuid.Parse(s)
		if err != nil {
			return fail(c, invalid("invalid person"))
		}
		in.ContactID = &cid
	}
	noteID, err := AddNote(db, a, id, in)
	if err != nil {
		return fail(c, err)
	}
	auditRequest(c, "DEAL_NOTE_ADD", id, map[string]interface{}{"interaction_id": noteID.String(), "kind": in.Kind})
	return c.JSON(http.StatusCreated, response.Success(map[string]string{"id": noteID.String()}))
}

// ---- configuration ----

func (h *Handler) settingsAnswer(c echo.Context, db *gorm.DB, a Actor, status int) error {
	m, err := GetMeta(db, a, true)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(status, response.Success(m))
}

type stageReq struct {
	Name           *string   `json:"name"`
	RequiredFields *[]string `json:"required_fields"`
	Probability    *int      `json:"probability"`
	ExpectedDays   *int      `json:"expected_days"`
	AfterStageID   string    `json:"after_stage_id"`
}

func (r stageReq) input() (StageInput, error) {
	in := StageInput{Name: r.Name, RequiredFields: r.RequiredFields, Probability: r.Probability, ExpectedDays: r.ExpectedDays}
	if s := strings.TrimSpace(r.AfterStageID); s != "" {
		id, err := uuid.Parse(s)
		if err != nil {
			return in, invalid("invalid stage")
		}
		in.AfterStageID = &id
	}
	return in, nil
}

// AddStage adds an open stage.
func (h *Handler) AddStage(c echo.Context) error {
	a, db, err := h.ctx(c)
	if err != nil {
		return unauthorized(c)
	}
	var req stageReq
	if err := decode(c, &req); err != nil {
		return fail(c, err)
	}
	in, err := req.input()
	if err != nil {
		return fail(c, err)
	}
	s, err := AddStage(db, a, in)
	if err != nil {
		return fail(c, err)
	}
	auditRequest(c, "DEAL_STAGE_ADD", s.ID, map[string]interface{}{"key": s.Key, "required_fields": gateList(s.RequiredFields)})
	return h.settingsAnswer(c, db, a, http.StatusCreated)
}

// UpdateStage renames a stage or changes its gate.
func (h *Handler) UpdateStage(c echo.Context) error {
	a, db, err := h.ctx(c)
	if err != nil {
		return unauthorized(c)
	}
	id, err := param(c, "stageId")
	if err != nil {
		return fail(c, err)
	}
	var req stageReq
	if err := decode(c, &req); err != nil {
		return fail(c, err)
	}
	in, _ := req.input()
	changed, err := UpdateStage(db, a, id, in)
	if err != nil {
		return fail(c, err)
	}
	details := map[string]interface{}{"fields": changed}
	if req.RequiredFields != nil {
		details["required_fields"] = *req.RequiredFields
	}
	auditRequest(c, "DEAL_STAGE_UPDATE", id, details)
	return h.settingsAnswer(c, db, a, http.StatusOK)
}

// ReorderStages sets the order of the open stages.
func (h *Handler) ReorderStages(c echo.Context) error {
	a, db, err := h.ctx(c)
	if err != nil {
		return unauthorized(c)
	}
	var req struct {
		StageIDs []string `json:"stage_ids"`
	}
	if err := decode(c, &req); err != nil {
		return fail(c, err)
	}
	ids := []uuid.UUID{}
	for _, s := range req.StageIDs {
		id, err := uuid.Parse(strings.TrimSpace(s))
		if err != nil {
			return fail(c, invalid("invalid stage"))
		}
		ids = append(ids, id)
	}
	if err := ReorderStages(db, a, ids); err != nil {
		return fail(c, err)
	}
	auditRequest(c, "DEAL_STAGE_ORDER", uuid.Nil, map[string]interface{}{"stage_ids": req.StageIDs})
	return h.settingsAnswer(c, db, a, http.StatusOK)
}

// RemoveStage removes an empty open stage.
func (h *Handler) RemoveStage(c echo.Context) error {
	a, db, err := h.ctx(c)
	if err != nil {
		return unauthorized(c)
	}
	id, err := param(c, "stageId")
	if err != nil {
		return fail(c, err)
	}
	var req struct {
		MoveToStageID string `json:"move_to_stage_id"`
	}
	if c.Request().ContentLength != 0 {
		if err := decode(c, &req); err != nil {
			return fail(c, err)
		}
	}
	var moveTo *uuid.UUID
	if v := strings.TrimSpace(req.MoveToStageID); v != "" {
		t, err := uuid.Parse(v)
		if err != nil {
			return fail(c, invalid("invalid stage"))
		}
		moveTo = &t
	}
	moved, err := RemoveStage(db, a, id, moveTo)
	if err != nil {
		return fail(c, err)
	}
	details := map[string]interface{}{"deals_moved": moved}
	if moveTo != nil {
		details["move_to_stage_id"] = moveTo.String()
	}
	auditRequest(c, "DEAL_STAGE_REMOVE", id, details)
	return h.settingsAnswer(c, db, a, http.StatusOK)
}

// AddLossReason adds a loss reason.
func (h *Handler) AddLossReason(c echo.Context) error {
	a, db, err := h.ctx(c)
	if err != nil {
		return unauthorized(c)
	}
	var req struct {
		Label string `json:"label"`
	}
	if err := decode(c, &req); err != nil {
		return fail(c, err)
	}
	r, err := AddLossReason(db, a, req.Label)
	if err != nil {
		return fail(c, err)
	}
	auditRequest(c, "DEAL_LOSS_REASON_ADD", r.ID, nil)
	return h.settingsAnswer(c, db, a, http.StatusCreated)
}

// UpdateLossReason renames or archives a loss reason.
func (h *Handler) UpdateLossReason(c echo.Context) error {
	a, db, err := h.ctx(c)
	if err != nil {
		return unauthorized(c)
	}
	id, err := param(c, "reasonId")
	if err != nil {
		return fail(c, err)
	}
	var req struct {
		Label    *string `json:"label"`
		Archived *bool   `json:"archived"`
	}
	if err := decode(c, &req); err != nil {
		return fail(c, err)
	}
	if err := UpdateLossReason(db, a, id, req.Label, req.Archived); err != nil {
		return fail(c, err)
	}
	auditRequest(c, "DEAL_LOSS_REASON_UPDATE", id, map[string]interface{}{"renamed": req.Label != nil, "archived": req.Archived})
	return h.settingsAnswer(c, db, a, http.StatusOK)
}

// SetRate adds or replaces an exchange rate.
func (h *Handler) SetRate(c echo.Context) error {
	a, db, err := h.ctx(c)
	if err != nil {
		return unauthorized(c)
	}
	var req struct {
		Currency      string  `json:"currency"`
		Rate          float64 `json:"rate"`
		EffectiveDate string  `json:"effective_date"`
	}
	if err := decode(c, &req); err != nil {
		return fail(c, err)
	}
	day, err := parseDay(req.EffectiveDate)
	if err != nil {
		return fail(c, err)
	}
	in := RateInput{Currency: req.Currency, Rate: req.Rate}
	if day != nil {
		in.EffectiveDate = *day
	}
	r, err := SetRate(db, a, in)
	if err != nil {
		return fail(c, err)
	}
	// the rate itself is configuration, not personal data: it is recorded
	auditRequest(c, "DEAL_RATE_SET", r.ID, map[string]interface{}{"currency": r.Currency, "rate": r.Rate, "effective_date": r.EffectiveDate.Format("2006-01-02")})
	return h.settingsAnswer(c, db, a, http.StatusCreated)
}

// RemoveRate removes an exchange rate.
func (h *Handler) RemoveRate(c echo.Context) error {
	a, db, err := h.ctx(c)
	if err != nil {
		return unauthorized(c)
	}
	id, err := param(c, "rateId")
	if err != nil {
		return fail(c, err)
	}
	if err := RemoveRate(db, a, id); err != nil {
		return fail(c, err)
	}
	auditRequest(c, "DEAL_RATE_REMOVE", id, nil)
	return h.settingsAnswer(c, db, a, http.StatusOK)
}
