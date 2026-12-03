package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"
)

// Review point 7: one signing system. The old endpoint no longer creates
// requests; it answers 410 and points to envelopes.
func TestOldSignatureRequestEndpointIsRetired(t *testing.T) {
	e := echo.New()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/signatures/request", strings.NewReader(`{"document_id":"x"}`))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	rec := httptest.NewRecorder()
	if err := NewSignatureHandler(nil).RequestSignature(e.NewContext(req, rec)); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusGone || !strings.Contains(rec.Body.String(), "/api/v1/esign/envelopes") {
		t.Fatalf("got %d %s", rec.Code, rec.Body.String())
	}
}
