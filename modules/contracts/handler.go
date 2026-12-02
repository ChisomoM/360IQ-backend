package contracts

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

// Handler serves /contracts. Route middleware checks contracts.view,
// contracts.manage and profiles.view; access to each contract follows its
// document's access rules and is checked here.
type Handler struct{ svc *Service }

// NewHandler returns the ContractIQ HTTP handler.
func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

type reqCtx struct {
	actor profiles.Actor
	db    *gorm.DB
}

func (h *Handler) ctx(c echo.Context) (*reqCtx, error) {
	tenantID, _ := c.Get("tenantID").(string)
	db, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantID == "" {
		return nil, errors.New("missing tenant context")
	}
	user, _ := c.Get("user").(*models.User)
	uid, err := uuid.Parse(func() string { s, _ := c.Get("user_id").(string); return s }())
	if err != nil || user == nil {
		return nil, errors.New("missing user context")
	}
	return &reqCtx{db: db, actor: profiles.Actor{
		UserID: uid, TenantID: tenantID, User: user,
		CanSeeSensitive: services.UserHasPermission(clean(db), user, profiles.PermViewSensitive),
	}}, nil
}

func fail(c echo.Context, err error) error {
	switch {
	case errors.Is(err, ErrNotFound), errors.Is(err, profiles.ErrNotFound):
		return c.JSON(http.StatusNotFound, response.Error("Not found"))
	case errors.Is(err, ErrForbidden):
		return c.JSON(http.StatusForbidden, response.Error("You do not have access to this contract."))
	case errors.Is(err, ErrInvalid):
		return c.JSON(http.StatusBadRequest, response.Error(UserMessage(err)))
	case errors.Is(err, ErrConflict):
		return c.JSON(http.StatusConflict, response.Error(UserMessage(err)))
	}
	c.Logger().Errorf("contracts: %v", err)
	return c.JSON(http.StatusInternalServerError, response.Error("Something went wrong. Please try again."))
}

// auditRequest names the action for the audit middleware, which writes one
// audit row per successful change. Details hold ids and field names, never values.
func auditRequest(c echo.Context, action string, id uuid.UUID, details map[string]interface{}) {
	b, _ := json.Marshal(details)
	c.Set("audit_action", action)
	c.Set("audit_resource", "contracts")
	c.Set("audit_resource_id", id.String())
	c.Set("audit_details", string(b))
}

// respond answers a change with the contract as it is now, without recording a view.
func (h *Handler) respond(c echo.Context, rc *reqCtx, id uuid.UUID, status int) error {
	v, err := h.svc.DetailFor(rc.db, rc.actor, id, false)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(status, response.Success(v))
}

func param(c echo.Context, name string) (uuid.UUID, error) {
	id, err := uuid.Parse(strings.TrimSpace(c.Param(name)))
	if err != nil {
		return uuid.Nil, invalid("invalid id")
	}
	return id, nil
}

func decode(c echo.Context, v interface{}) error {
	if err := json.NewDecoder(io.LimitReader(c.Request().Body, 64<<10)).Decode(v); err != nil {
		return invalid("invalid request body")
	}
	return nil
}

func ids(list []string) ([]uuid.UUID, error) {
	out := []uuid.UUID{}
	for _, s := range list {
		id, err := uuid.Parse(strings.TrimSpace(s))
		if err != nil {
			return nil, invalid("invalid id")
		}
		out = append(out, id)
	}
	return out, nil
}

// Meta returns the term list, statuses and the caller's capabilities.
func (h *Handler) Meta(c echo.Context) error {
	rc, err := h.ctx(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	return c.JSON(http.StatusOK, response.Success(map[string]interface{}{
		"terms":           Terms,
		"statuses":        StatusLabels,
		"uncertain_below": UncertainBelow,
		"ai_available":    h.svc.AI != nil && h.svc.Files != nil,
		"can_manage":      services.UserHasPermission(clean(rc.db), rc.actor.User, PermManage),
		"notice_window":   NoticeWindowDays,
	}))
}

// List returns contracts, soonest key date first. ?company_id= &status= &q=
func (h *Handler) List(c echo.Context) error {
	rc, err := h.ctx(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	f := ListFilter{Status: strings.TrimSpace(c.QueryParam("status")), Query: c.QueryParam("q")}
	if v := strings.TrimSpace(c.QueryParam("company_id")); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			return fail(c, invalid("invalid company"))
		}
		f.CompanyID = &id
	}
	list, err := h.svc.List(rc.db, rc.actor, f)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.Success(list))
}

// Create puts a contract layer on a document uploaded through /documents.
func (h *Handler) Create(c echo.Context) error {
	rc, err := h.ctx(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	var req struct {
		DocumentID string   `json:"document_id"`
		AccountID  string   `json:"account_id"`
		SignerIDs  []string `json:"signer_ids"`
		DealID     string   `json:"deal_id"`
		DealRef    string   `json:"deal_ref"`
		Title      string   `json:"title"`
	}
	if err := decode(c, &req); err != nil {
		return fail(c, err)
	}
	docID, err1 := uuid.Parse(req.DocumentID)
	accID, err2 := uuid.Parse(req.AccountID)
	if err1 != nil {
		return fail(c, invalid("choose the contract file"))
	}
	if err2 != nil {
		return fail(c, invalid("choose the company the contract is with"))
	}
	signers, err := ids(req.SignerIDs)
	if err != nil {
		return fail(c, err)
	}
	in := CreateInput{DocumentID: docID, AccountID: accID, SignerIDs: signers, DealID: req.DealID, Title: req.Title}
	if strings.TrimSpace(req.DealRef) != "" {
		ref, err := uuid.Parse(strings.TrimSpace(req.DealRef))
		if err != nil {
			return fail(c, invalid("invalid deal"))
		}
		in.DealRef = &ref
	}
	ct, err := h.svc.Create(rc.db, rc.actor, in)
	if err != nil {
		return fail(c, err)
	}
	auditRequest(c, "CONTRACT_CREATE", ct.ID, map[string]interface{}{
		"document_id": ct.DocumentID.String(), "account_id": ct.AccountID.String(), "signers": len(signers), "deal_id_set": ct.DealID != "", "deal_ref_set": ct.DealRef != nil,
	})
	return h.respond(c, rc, ct.ID, http.StatusCreated)
}

// Get returns one contract with its terms.
func (h *Handler) Get(c echo.Context) error {
	rc, err := h.ctx(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	id, err := param(c, "id")
	if err != nil {
		return fail(c, err)
	}
	// a refresh while the file is read (?poll=1) is not a new view
	v, err := h.svc.DetailFor(rc.db, rc.actor, id, c.QueryParam("poll") != "1")
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.Success(v))
}

// Update changes the title, deal id or signers.
func (h *Handler) Update(c echo.Context) error {
	rc, err := h.ctx(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	id, err := param(c, "id")
	if err != nil {
		return fail(c, err)
	}
	var req struct {
		Title     *string   `json:"title"`
		DealID    *string   `json:"deal_id"`
		DealRef   *string   `json:"deal_ref"` // "" unlinks the deal
		SignerIDs *[]string `json:"signer_ids"`
	}
	if err := decode(c, &req); err != nil {
		return fail(c, err)
	}
	in := UpdateInput{Title: req.Title, DealID: req.DealID}
	if req.DealRef != nil {
		in.DealRefSet = true
		if v := strings.TrimSpace(*req.DealRef); v != "" {
			ref, err := uuid.Parse(v)
			if err != nil {
				return fail(c, invalid("invalid deal"))
			}
			in.DealRef = &ref
		}
	}
	if req.SignerIDs != nil {
		s, err := ids(*req.SignerIDs)
		if err != nil {
			return fail(c, err)
		}
		in.SignerIDs = &s
	}
	changed, err := h.svc.Update(rc.db, rc.actor, id, in)
	if err != nil {
		return fail(c, err)
	}
	auditRequest(c, "CONTRACT_UPDATE", id, map[string]interface{}{"fields": changed})
	return h.respond(c, rc, id, http.StatusOK)
}

// Reread reads the file again.
func (h *Handler) Reread(c echo.Context) error {
	rc, err := h.ctx(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	id, err := param(c, "id")
	if err != nil {
		return fail(c, err)
	}
	if err := h.svc.Reread(rc.db, rc.actor, id); err != nil {
		return fail(c, err)
	}
	auditRequest(c, "CONTRACT_REREAD", id, nil)
	return h.respond(c, rc, id, http.StatusOK)
}

func (h *Handler) term(c echo.Context, action string, act func(rc *reqCtx, id, termID uuid.UUID) error) error {
	rc, err := h.ctx(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	id, err := param(c, "id")
	if err != nil {
		return fail(c, err)
	}
	termID, err := param(c, "termId")
	if err != nil {
		return fail(c, err)
	}
	if err := act(rc, id, termID); err != nil {
		return fail(c, err)
	}
	auditRequest(c, action, id, map[string]interface{}{"term_id": termID.String()})
	return h.respond(c, rc, id, http.StatusOK)
}

// ConfirmTerm accepts a term as read.
func (h *Handler) ConfirmTerm(c echo.Context) error {
	return h.term(c, "CONTRACT_TERM_CONFIRM", func(rc *reqCtx, id, termID uuid.UUID) error { return h.svc.ConfirmTerm(rc.db, rc.actor, id, termID) })
}

// EditTerm sets a term's value.
func (h *Handler) EditTerm(c echo.Context) error {
	var req struct {
		Value string `json:"value"`
	}
	if err := decode(c, &req); err != nil {
		return fail(c, err)
	}
	return h.term(c, "CONTRACT_TERM_EDIT", func(rc *reqCtx, id, termID uuid.UUID) error {
		return h.svc.EditTerm(rc.db, rc.actor, id, termID, req.Value)
	})
}

// RejectTerm rejects a term.
func (h *Handler) RejectTerm(c echo.Context) error {
	return h.term(c, "CONTRACT_TERM_REJECT", func(rc *reqCtx, id, termID uuid.UUID) error { return h.svc.RejectTerm(rc.db, rc.actor, id, termID) })
}

// AddTerm records a term typed by a person.
func (h *Handler) AddTerm(c echo.Context) error {
	rc, err := h.ctx(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	id, err := param(c, "id")
	if err != nil {
		return fail(c, err)
	}
	var req struct {
		Key    string `json:"key"`
		Value  string `json:"value"`
		Quote  string `json:"quote"`
		Page   int    `json:"page"`
		Clause string `json:"clause"`
	}
	if err := decode(c, &req); err != nil {
		return fail(c, err)
	}
	termID, err := h.svc.AddTerm(rc.db, rc.actor, id, AddTermInput{Key: req.Key, Value: req.Value, Quote: req.Quote, Page: req.Page, Clause: req.Clause})
	if err != nil {
		return fail(c, err)
	}
	auditRequest(c, "CONTRACT_TERM_ADD", id, map[string]interface{}{"term_id": termID.String(), "key": req.Key})
	return h.respond(c, rc, id, http.StatusOK)
}

// Alerts lists the caller's reminders. ?limit=
func (h *Handler) Alerts(c echo.Context) error {
	rc, err := h.ctx(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	limit, _ := strconv.Atoi(c.QueryParam("limit"))
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	list, unread, err := h.svc.MyAlerts(rc.db, rc.actor, limit)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.Success(map[string]interface{}{"alerts": list, "unread": unread}))
}

// ReadAlert marks a reminder as read.
func (h *Handler) ReadAlert(c echo.Context) error {
	rc, err := h.ctx(c)
	if err != nil {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	id, err := param(c, "alertId")
	if err != nil {
		return fail(c, err)
	}
	if err := h.svc.MarkAlertRead(rc.db, rc.actor, id); err != nil {
		return fail(c, err)
	}
	auditRequest(c, "CONTRACT_ALERT_READ", id, nil)
	return c.JSON(http.StatusOK, response.Success(map[string]bool{"ok": true}))
}
