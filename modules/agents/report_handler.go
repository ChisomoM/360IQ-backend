package agents

// report_handler.go (R5): HTTP handlers for the AI cost views. All of them are
// GET, and the tenant always comes from the request context, never from the
// caller's parameters.

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"backend/pkg/response"

	"github.com/google/uuid"
	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

// PermAICosts is the route permission of the cost views. It is an existing
// seeded code that only the administrator roles hold by default.
const PermAICosts = "system.settings"

// Limits of a cost report request.
const (
	ReportDefaultDays  = 30
	ReportMaxDays      = 366
	ReportDefaultLimit = 50
	ReportMaxLimit     = 200
	ReportMaxOffset    = 100000
)

// ReportHandler serves /ai-costs.
type ReportHandler struct {
	Now func() time.Time // nil: time.Now
}

// NewReportHandler returns the cost report HTTP handler.
func NewReportHandler() *ReportHandler { return &ReportHandler{} }

func (h *ReportHandler) now() time.Time {
	if h.Now != nil {
		return h.Now().UTC()
	}
	return time.Now().UTC()
}

// reportScope returns the request's database session and tenant.
func reportScope(c echo.Context) (*gorm.DB, string, bool) {
	tenantID, _ := c.Get("tenantID").(string)
	db, ok := c.Get("db").(*gorm.DB)
	if !ok || tenantID == "" {
		return nil, "", false
	}
	return db.Session(&gorm.Session{NewDB: true}).WithContext(c.Request().Context()), tenantID, true
}

// reportTime reads an RFC 3339 time or a YYYY-MM-DD date (UTC). dateOnly tells
// which it was.
func reportTime(v string) (t time.Time, dateOnly bool, err error) {
	if t, err = time.Parse(time.DateOnly, v); err == nil {
		return t, true, nil
	}
	t, err = time.Parse(time.RFC3339, v)
	return t.UTC(), false, err
}

// query reads from, to, limit and offset. The error text is safe to show.
func (h *ReportHandler) query(c echo.Context) (ReportQuery, error) {
	q := ReportQuery{To: h.now(), Limit: ReportDefaultLimit}
	if v := c.QueryParam("to"); v != "" {
		t, dateOnly, err := reportTime(v)
		if err != nil {
			return q, errors.New("to must be a date (YYYY-MM-DD) or an RFC 3339 time")
		}
		if dateOnly {
			t = t.AddDate(0, 0, 1) // the whole day is included
		}
		q.To = t
	}
	q.From = q.To.AddDate(0, 0, -ReportDefaultDays)
	if v := c.QueryParam("from"); v != "" {
		t, _, err := reportTime(v)
		if err != nil {
			return q, errors.New("from must be a date (YYYY-MM-DD) or an RFC 3339 time")
		}
		q.From = t
	}
	if !q.From.Before(q.To) {
		return q, errors.New("from must be before to")
	}
	if q.To.Sub(q.From) > ReportMaxDays*24*time.Hour {
		return q, errors.New("the date range may not be longer than " + strconv.Itoa(ReportMaxDays) + " days")
	}
	if v := c.QueryParam("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return q, errors.New("limit must be a positive number")
		}
		q.Limit = min(n, ReportMaxLimit)
	}
	if v := c.QueryParam("offset"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > ReportMaxOffset {
			return q, errors.New("offset must be between 0 and " + strconv.Itoa(ReportMaxOffset))
		}
		q.Offset = n
	}
	return q, nil
}

func reportFail(c echo.Context, err error) error {
	if errors.Is(err, ErrRunNotFound) {
		return c.JSON(http.StatusNotFound, response.Error("Not found"))
	}
	c.Logger().Errorf("ai cost report: %v", err)
	return c.JSON(http.StatusInternalServerError, response.Error("Something went wrong. Please try again."))
}

// serve reads the scope and the query, then writes what load returns together
// with the period.
func (h *ReportHandler) serve(c echo.Context, load func(db *gorm.DB, tenantID string, q ReportQuery) (map[string]any, error)) error {
	db, tenantID, ok := reportScope(c)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	q, err := h.query(c)
	if err != nil {
		return c.JSON(http.StatusBadRequest, response.Error(err.Error()))
	}
	out, err := load(db, tenantID, q)
	if err != nil {
		return reportFail(c, err)
	}
	out["from"], out["to"] = q.From, q.To
	return c.JSON(http.StatusOK, response.Success(out))
}

func reportPage(items any, total int64, q ReportQuery) map[string]any {
	return map[string]any{"items": items, "total": total, "limit": q.Limit, "offset": q.Offset}
}

// Runs handles GET /ai-costs/runs?from=&to=&limit=&offset=
func (h *ReportHandler) Runs(c echo.Context) error {
	return h.serve(c, func(db *gorm.DB, tenantID string, q ReportQuery) (map[string]any, error) {
		rows, total, err := ReportRuns(db, tenantID, q)
		return reportPage(rows, total, q), err
	})
}

// Run handles GET /ai-costs/runs/:id (the whole run, no period).
func (h *ReportHandler) Run(c echo.Context) error {
	db, tenantID, ok := reportScope(c)
	if !ok {
		return c.JSON(http.StatusUnauthorized, response.Error("Unauthorized"))
	}
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		return reportFail(c, ErrRunNotFound)
	}
	out, err := ReportRun(db, tenantID, id)
	if err != nil {
		return reportFail(c, err)
	}
	return c.JSON(http.StatusOK, response.Success(out))
}

// Companies handles GET /ai-costs/companies?from=&to=&limit=&offset=
func (h *ReportHandler) Companies(c echo.Context) error {
	return h.serve(c, func(db *gorm.DB, tenantID string, q ReportQuery) (map[string]any, error) {
		rows, total, other, err := ReportCompanies(db, tenantID, q)
		out := reportPage(rows, total, q)
		out["unattributed"] = other
		return out, err
	})
}

// Features handles GET /ai-costs/features?from=&to=&limit=&offset=
func (h *ReportHandler) Features(c echo.Context) error {
	return h.serve(c, func(db *gorm.DB, tenantID string, q ReportQuery) (map[string]any, error) {
		rows, total, err := ReportFeatures(db, tenantID, q)
		return reportPage(rows, total, q), err
	})
}

// Tenant handles GET /ai-costs/tenant?from=&to= (the caller's own tenant).
func (h *ReportHandler) Tenant(c echo.Context) error {
	return h.serve(c, func(db *gorm.DB, tenantID string, q ReportQuery) (map[string]any, error) {
		totals, err := ReportTenant(db, tenantID, q)
		return map[string]any{"tenant_id": tenantID, "totals": totals}, err
	})
}
