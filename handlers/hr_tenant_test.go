package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"backend/internal/testdb"
	"backend/models"
	"backend/services"

	"github.com/labstack/echo/v4"
	"gorm.io/gorm"
)

// The tenant middleware hands handlers a db scoped with WHERE tenant_id = ?,
// which filters reads but does not fill tenant_id on create. A leave request
// made through the API must come back in the list of the same tenant.
func TestLeaveRequestIsSavedInTheCallersTenant(t *testing.T) {
	base := testdb.NewBase(t)
	if err := base.AutoMigrate(&models.LeaveRequest{}); err != nil {
		t.Fatal(err)
	}
	const tenant = "tenant-a"
	u := testdb.User(t, base, tenant, "user")
	h := NewHRHandler(services.NewHRService())
	e := echo.New()
	call := func(method, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, "/api/v1/hr/leave", strings.NewReader(body))
		req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
		rec := httptest.NewRecorder()
		c := e.NewContext(req, rec)
		// what middleware/tenant.go sets
		c.Set("db", base.Where("tenant_id = ?", tenant).Session(&gorm.Session{NewDB: false}))
		c.Set("tenantID", tenant)
		c.Set("user_id", u.ID.String())
		var err error
		if method == http.MethodPost {
			err = h.CreateLeaveRequest(c)
		} else {
			err = h.ListLeaveRequests(c)
		}
		if err != nil {
			t.Fatal(err)
		}
		return rec
	}

	rec := call(http.MethodPost, `{"tenant_id":"someone-else","leave_type":"annual","start_date":"2026-12-14T00:00:00Z","end_date":"2026-12-18T00:00:00Z"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	var saved models.LeaveRequest
	base.First(&saved)
	if saved.TenantID != tenant {
		t.Fatalf("saved in tenant %q, want %q (the body may not choose it)", saved.TenantID, tenant)
	}

	rec = call(http.MethodGet, "")
	var out struct {
		Data []models.LeaveRequest `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Data) != 1 {
		t.Fatalf("the list shows %d requests, want the one just made", len(out.Data))
	}
}
