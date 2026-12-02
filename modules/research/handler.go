package research

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"backend/models"
	"backend/modules/profiles"
	"backend/pkg/response"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

// Handler serves /research. Route middleware checks profiles.view,
// profiles.manage or system.settings; the service checks everything else.
type Handler struct{ svc *Service }

// NewHandler returns the research HTTP handler.
func NewHandler(svc *Service) *Handler { return &Handler{svc: svc} }

func actorFrom(c echo.Context) (profiles.Actor, *gorm.DB, bool) {
	tenantID, _ := c.Get("tenantID").(string)
	db, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantID == "" {
		return profiles.Actor{}, nil, false
	}
	user, _ := c.Get("user").(*models.User)
	uidStr, _ := c.Get("user_id").(string)
	uid, err := uuid.Parse(uidStr)
	if err != nil || user == nil || user.ID != uid {
		return profiles.Actor{}, nil, false
	}
	return profiles.Actor{UserID: uid, TenantID: tenantID, User: user}, db, true
}

func unauthorized(c echo.Context) error {
	return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
}

// fail maps service errors to statuses with plain messages.
func fail(c echo.Context, err error) error {
	switch {
	case errors.Is(err, ErrNotFound):
		return c.JSON(http.StatusNotFound, response.Error("Not found."))
	case errors.Is(err, ErrForbidden):
		return c.JSON(http.StatusForbidden, response.Error("You do not have permission to do this."))
	case errors.Is(err, ErrAlreadyRunning):
		return c.JSON(http.StatusConflict, response.Error("Research is already running for this company."))
	case errors.Is(err, ErrSpendCap):
		return c.JSON(http.StatusConflict, response.Error("This company has reached its research spending limit for the last 30 days."))
	case errors.Is(err, ErrFinished):
		return c.JSON(http.StatusConflict, response.Error("This research has already finished."))
	case errors.Is(err, ErrUnavailable):
		return c.JSON(http.StatusServiceUnavailable, response.Error("Research is not available right now."))
	case errors.Is(err, ErrInvalid):
		return c.JSON(http.StatusBadRequest, response.Error(strings.TrimPrefix(err.Error(), ErrInvalid.Error()+": ")))
	}
	c.Logger().Errorf("research: %v", err)
	return c.JSON(http.StatusInternalServerError, response.Error("Something went wrong. Please try again."))
}

func idParam(c echo.Context) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param("id"))
	return id, err == nil
}

// Overview handles GET /research/companies/:id.
func (h *Handler) Overview(c echo.Context) error {
	actor, db, ok := actorFrom(c)
	if !ok {
		return unauthorized(c)
	}
	id, ok := idParam(c)
	if !ok {
		return fail(c, ErrNotFound)
	}
	out, err := h.svc.Overview(c.Request().Context(), db, actor, id)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.Success(out))
}

type startBody struct {
	Reason string `json:"reason"`
	Focus  string `json:"focus"`
}

// readBody decodes a small JSON body; an empty body is allowed.
func readBody(c echo.Context, v any) bool {
	dec := json.NewDecoder(io.LimitReader(c.Request().Body, 16<<10))
	err := dec.Decode(v)
	return err == nil || errors.Is(err, io.EOF)
}

// Start handles POST /research/companies/:id/runs with {reason, focus}. It
// returns the new report.
func (h *Handler) Start(c echo.Context) error {
	actor, db, ok := actorFrom(c)
	if !ok {
		return unauthorized(c)
	}
	id, ok := idParam(c)
	if !ok {
		return fail(c, ErrNotFound)
	}
	var body startBody
	if !readBody(c, &body) {
		return c.JSON(http.StatusBadRequest, response.Error("The request body is not valid JSON."))
	}
	rep, err := h.svc.StartReport(c.Request().Context(), db, actor, id, StartInput{Reason: body.Reason, Focus: body.Focus, Trigger: TriggerManual})
	if err != nil {
		return fail(c, err)
	}
	view, err := h.svc.ReportView(db, actor, rep)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.Success(view))
}

// GetReport handles GET /research/reports/:id.
func (h *Handler) GetReport(c echo.Context) error {
	actor, db, ok := actorFrom(c)
	if !ok {
		return unauthorized(c)
	}
	id, ok := idParam(c)
	if !ok {
		return fail(c, ErrNotFound)
	}
	view, err := h.svc.GetReport(c.Request().Context(), db, actor, id)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.Success(view))
}

// CancelReport handles POST /research/reports/:id/cancel.
func (h *Handler) CancelReport(c echo.Context) error {
	actor, db, ok := actorFrom(c)
	if !ok {
		return unauthorized(c)
	}
	id, ok := idParam(c)
	if !ok {
		return fail(c, ErrNotFound)
	}
	rep, err := h.svc.CancelReport(c.Request().Context(), db, actor, id)
	if err != nil {
		return fail(c, err)
	}
	view, err := h.svc.ReportView(db, actor, rep)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.Success(view))
}

// GetSettings handles GET /research/settings.
func (h *Handler) GetSettings(c echo.Context) error {
	actor, db, ok := actorFrom(c)
	if !ok {
		return unauthorized(c)
	}
	out, err := h.svc.GetSettings(db, actor)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.Success(out))
}

// SaveSettings handles PUT /research/settings with {about}.
func (h *Handler) SaveSettings(c echo.Context) error {
	actor, db, ok := actorFrom(c)
	if !ok {
		return unauthorized(c)
	}
	var body struct {
		About string `json:"about"`
	}
	if !readBody(c, &body) {
		return c.JSON(http.StatusBadRequest, response.Error("The request body is not valid JSON."))
	}
	out, err := h.svc.SaveSettings(db, actor, body.About)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.Success(out))
}

// GetRun handles GET /research/runs/:id.
func (h *Handler) GetRun(c echo.Context) error {
	actor, db, ok := actorFrom(c)
	if !ok {
		return unauthorized(c)
	}
	id, ok := idParam(c)
	if !ok {
		return fail(c, ErrNotFound)
	}
	run, steps, err := h.svc.GetRun(db, actor, id)
	if err != nil {
		return fail(c, err)
	}
	return c.JSON(http.StatusOK, response.Success(map[string]any{"run": run, "steps": steps}))
}
