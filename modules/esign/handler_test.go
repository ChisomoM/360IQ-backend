package esign_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"backend/modules/esign"

	"github.com/labstack/echo/v4"
)

// The inbox and notification routes have no permission middleware, so nothing
// has put the user in the context. They must still answer: a 401 here signs the
// person out of the app.
func TestRoutesWithoutAPermissionStillKnowTheUser(t *testing.T) {
	e := newEnv(t)
	h := esign.NewHandler(e.svc)
	for name, call := range map[string]echo.HandlerFunc{"inbox": h.Inbox, "notifications": h.Notifications} {
		rec := httptest.NewRecorder()
		c := echo.New().NewContext(httptest.NewRequest(http.MethodGet, "/", nil), rec)
		c.Set("tenantID", tenant)
		c.Set("db", e.db)
		c.Set("user_id", e.user.ID.String())
		if err := call(c); err != nil {
			t.Fatal(err)
		}
		if rec.Code != http.StatusOK {
			t.Errorf("%s: status %d, body %s", name, rec.Code, rec.Body)
		}
	}
}
