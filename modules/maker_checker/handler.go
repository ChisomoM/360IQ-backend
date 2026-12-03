package maker_checker

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"backend/pkg/response"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

type handler struct{}

var _ Handler = (*handler)(nil)

// ---- request context ----

// scope is the request's db and tenant, as set by the tenant middleware. The
// tenant always comes from here, never from a request body.
func scope(c echo.Context) (*gorm.DB, string, bool) {
	db, ok := c.Get("db").(*gorm.DB)
	tenantID, _ := c.Get("tenantID").(string)
	if !ok || db == nil || tenantID == "" {
		return nil, "", false
	}
	return db, tenantID, true
}

func noDB(c echo.Context) error {
	return c.JSON(http.StatusInternalServerError, response.Error("Database connection error"))
}

func actor(c echo.Context, tenantID string) (Actor, bool) {
	s, _ := c.Get("user_id").(string)
	id, err := uuid.Parse(s)
	if err != nil || id == uuid.Nil {
		return Actor{}, false
	}
	return Actor{TenantID: tenantID, UserID: id}, true
}

func badSession(c echo.Context) error {
	return c.JSON(http.StatusUnauthorized, response.Error("Invalid user session"))
}

func badBody(c echo.Context) error {
	return c.JSON(http.StatusBadRequest, response.Error("Invalid request payload"))
}

// fail maps service errors to HTTP answers. notFoundMsg and internalMsg keep
// the messages the frontend already shows.
func fail(c echo.Context, err error, notFoundMsg, internalMsg string) error {
	switch {
	case errors.Is(err, ErrNotFound):
		return c.JSON(http.StatusNotFound, response.Error(notFoundMsg))
	case errors.Is(err, ErrInvalid):
		return c.JSON(http.StatusBadRequest, response.Error(UserMessage(err)))
	case errors.Is(err, ErrForbidden):
		return c.JSON(http.StatusForbidden, response.Error(UserMessage(err)))
	case errors.Is(err, ErrConflict):
		return c.JSON(http.StatusConflict, response.Error(UserMessage(err)))
	}
	c.Logger().Errorf("maker_checker: %v", err)
	return c.JSON(http.StatusInternalServerError, response.Error(internalMsg))
}

// decode reads a JSON body into v. An empty body leaves v as it is.
func decode(c echo.Context, v interface{}) error {
	err := json.NewDecoder(io.LimitReader(c.Request().Body, 1<<20)).Decode(v)
	if err == nil || errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

func ruleID(c echo.Context) (uuid.UUID, bool) {
	id, err := uuid.Parse(strings.TrimSpace(c.Param("ruleId")))
	return id, err == nil
}

func requestID(c echo.Context) (uuid.UUID, bool) {
	id, err := uuid.Parse(strings.TrimSpace(c.Param("requestId")))
	return id, err == nil
}

func badRule(c echo.Context) error {
	return c.JSON(http.StatusBadRequest, response.Error("Invalid rule ID"))
}

func badRequest(c echo.Context) error {
	return c.JSON(http.StatusBadRequest, response.Error("Invalid request ID"))
}

const (
	ruleNotFound    = "Rule not found"
	requestNotFound = "Request not found"
)

// ---- rules ----

// GetActionCodes lists the action codes a rule can name, grouped by resource.
func (h *handler) GetActionCodes(c echo.Context) error {
	return c.JSON(http.StatusOK, response.Success(response.GetAllActionCodes()))
}

// ruleRequest is the body of POST /admin/maker-checker/rules.
type ruleRequest struct {
	Name              string `json:"name"`
	ActionCode        string `json:"action_code"`
	RequiredApprovals int    `json:"required_approvals"`
	ApproverSlug      string `json:"approver_slug"`
	IsActive          *bool  `json:"is_active"`
}

func (h *handler) CreateRule(c echo.Context) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	var req ruleRequest
	if err := decode(c, &req); err != nil {
		return badBody(c)
	}
	r, err := CreateRule(db, tenantID, RuleInput(req))
	if err != nil {
		return fail(c, err, "", "Failed to create rule")
	}
	return c.JSON(http.StatusCreated, response.SuccessWithMessage("Maker-checker rule created successfully", r))
}

func (h *handler) GetRules(c echo.Context) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	f := RuleFilter{ActionCode: c.QueryParam("action_code")}
	if s := c.QueryParam("is_active"); s != "" {
		active := s == "true"
		f.IsActive = &active
	}
	rules, err := ListRules(db, tenantID, f)
	if err != nil {
		return fail(c, err, "", "Failed to fetch rules")
	}
	return c.JSON(http.StatusOK, response.Success(rules))
}

func (h *handler) GetRuleByID(c echo.Context) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	id, ok := ruleID(c)
	if !ok {
		return badRule(c)
	}
	r, err := GetRule(db, tenantID, id)
	if err != nil {
		return fail(c, err, ruleNotFound, "Failed to fetch rule")
	}
	return c.JSON(http.StatusOK, response.Success(r))
}

func isNull(r json.RawMessage) bool { return strings.TrimSpace(string(r)) == "null" }

// parseRulePatch reads the editable fields of a PUT body. Other keys (id,
// tenant_id, timestamps, resource, action) are ignored; null leaves a field as it is.
func parseRulePatch(raw map[string]json.RawMessage) (RulePatch, error) {
	var p RulePatch
	for k, v := range raw {
		if isNull(v) {
			continue
		}
		switch k {
		case "name", "action_code", "approver_slug":
			var s string
			if err := json.Unmarshal(v, &s); err != nil {
				return p, invalid("%s must be text", k)
			}
			switch k {
			case "name":
				p.Name = &s
			case "action_code":
				p.ActionCode = &s
			default:
				p.ApproverSlug = &s
			}
		case "required_approvals":
			var n int
			if err := json.Unmarshal(v, &n); err != nil {
				return p, invalid("required_approvals must be between %d and %d", minApprovals, maxApprovals)
			}
			p.RequiredApprovals = &n
		case "is_active":
			var b bool
			if err := json.Unmarshal(v, &b); err != nil {
				return p, invalid("is_active must be true or false")
			}
			p.IsActive = &b
		}
	}
	return p, nil
}

func (h *handler) UpdateRule(c echo.Context) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	id, ok := ruleID(c)
	if !ok {
		return badRule(c)
	}
	raw := map[string]json.RawMessage{}
	if err := decode(c, &raw); err != nil {
		return badBody(c)
	}
	p, err := parseRulePatch(raw)
	if err != nil {
		return fail(c, err, ruleNotFound, "Failed to update rule")
	}
	if err := UpdateRule(db, tenantID, id, p); err != nil {
		return fail(c, err, ruleNotFound, "Failed to update rule")
	}
	return c.JSON(http.StatusOK, response.SuccessWithMessage("Rule updated successfully", nil))
}

func (h *handler) ToggleRule(c echo.Context) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	id, ok := ruleID(c)
	if !ok {
		return badRule(c)
	}
	if _, err := ToggleRule(db, tenantID, id); err != nil {
		return fail(c, err, ruleNotFound, "Failed to toggle rule")
	}
	return c.JSON(http.StatusOK, response.SuccessWithMessage("Rule toggled successfully", nil))
}

func (h *handler) DeleteRule(c echo.Context) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	id, ok := ruleID(c)
	if !ok {
		return badRule(c)
	}
	if err := DeleteRule(db, tenantID, id); err != nil {
		return fail(c, err, ruleNotFound, "Failed to delete rule")
	}
	return c.JSON(http.StatusOK, response.SuccessWithMessage("Rule deleted successfully", nil))
}

// ---- requests ----

// requestBody is the body of POST /maker-checker/requests. The initiator,
// tenant and status come from the server.
type requestBody struct {
	ActionCode   string          `json:"action_code"`
	ResourceType string          `json:"resource_type"`
	ResourceID   *uuid.UUID      `json:"resource_id"`
	Reason       string          `json:"reason"`
	RequestData  json.RawMessage `json:"request_data"`
}

type commentBody struct {
	Comment string `json:"comment"`
}

func (h *handler) CreateRequest(c echo.Context) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	a, ok := actor(c, tenantID)
	if !ok {
		return badSession(c)
	}
	var body requestBody
	if err := decode(c, &body); err != nil {
		return badBody(c)
	}
	r, err := CreateRequest(db, a, RequestInput(body))
	if err != nil {
		return fail(c, err, "", "Failed to create request")
	}
	return c.JSON(http.StatusCreated, response.SuccessWithMessage("Maker-checker request created successfully", r))
}

func (h *handler) GetRequests(c echo.Context) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	reqs, err := ListRequests(db, tenantID, RequestFilter{Status: c.QueryParam("status"), ActionCode: c.QueryParam("action_code")})
	if err != nil {
		return fail(c, err, "", "Failed to fetch requests")
	}
	return c.JSON(http.StatusOK, response.Success(reqs))
}

func (h *handler) GetRequestByID(c echo.Context) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	id, ok := requestID(c)
	if !ok {
		return badRequest(c)
	}
	r, err := GetRequest(db, tenantID, id)
	if err != nil {
		return fail(c, err, requestNotFound, "Failed to fetch request")
	}
	return c.JSON(http.StatusOK, response.Success(r))
}

// decide reads the request id and comment and runs fn for the signed-in user.
func (h *handler) decide(c echo.Context, fn func(*gorm.DB, Actor, uuid.UUID, string) error, done, internal string) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	id, ok := requestID(c)
	if !ok {
		return badRequest(c)
	}
	var body commentBody
	if err := decode(c, &body); err != nil {
		return badBody(c)
	}
	a, ok := actor(c, tenantID)
	if !ok {
		return badSession(c)
	}
	if err := fn(db, a, id, body.Comment); err != nil {
		return fail(c, err, requestNotFound, internal)
	}
	return c.JSON(http.StatusOK, response.SuccessWithMessage(done, nil))
}

func (h *handler) ApproveRequest(c echo.Context) error {
	approve := func(db *gorm.DB, a Actor, id uuid.UUID, comment string) error {
		_, err := ApproveRequest(db, a, id, comment)
		return err
	}
	return h.decide(c, approve, "Request approved successfully", "Failed to approve request")
}

func (h *handler) RejectRequest(c echo.Context) error {
	return h.decide(c, RejectRequest, "Request rejected successfully", "Failed to reject request")
}

func (h *handler) ExecuteRequest(c echo.Context) error {
	db, tenantID, ok := scope(c)
	if !ok {
		return noDB(c)
	}
	id, ok := requestID(c)
	if !ok {
		return badRequest(c)
	}
	if err := ExecuteRequest(db, tenantID, id); err != nil {
		return fail(c, err, requestNotFound, "Failed to execute request")
	}
	return c.JSON(http.StatusOK, response.SuccessWithMessage("Request executed successfully", nil))
}
