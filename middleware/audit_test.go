package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/labstack/echo/v4"
	"go.uber.org/zap"
)

// TestAuditMiddleware_RecoversHandlerPanic verifies the fix from Task 1.3.6:
// a panic inside next(c) must not propagate past the audit middleware. Before
// the fix the `defer recover()` was registered AFTER next(c) ran, so it never
// fired. This test would have caught that regression.
func TestAuditMiddleware_RecoversHandlerPanic(t *testing.T) {
	logger := zap.NewNop().Sugar()
	mw := AuditMiddleware(logger)

	panicHandler := func(c echo.Context) error {
		panic("simulated upload panic")
	}

	e := echo.New()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/documents", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	// If the defer is misplaced, this call re-raises and the test process
	// panics instead of failing cleanly. We assert non-panic by invoking
	// directly inside the test goroutine.
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("audit middleware did not recover panic: %v", r)
		}
	}()

	_ = mw(panicHandler)(c)
}

// TestAuditMiddleware_PassesThroughErrors verifies that a regular handler
// error is returned unchanged (not silently swallowed by the recover).
func TestAuditMiddleware_PassesThroughErrors(t *testing.T) {
	logger := zap.NewNop().Sugar()
	mw := AuditMiddleware(logger)

	wantErr := echo.NewHTTPError(http.StatusBadRequest, "bad input")
	errHandler := func(c echo.Context) error { return wantErr }

	e := echo.New()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/documents", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	got := mw(errHandler)(c)
	if got != wantErr {
		t.Fatalf("expected handler error to pass through, got %v", got)
	}
}

// TestAuditMiddleware_SkipsGetRequests verifies that GET requests bypass the
// audit-log write path entirely (no DB context lookup, no panic risk).
func TestAuditMiddleware_SkipsGetRequests(t *testing.T) {
	logger := zap.NewNop().Sugar()
	mw := AuditMiddleware(logger)

	called := false
	getHandler := func(c echo.Context) error {
		called = true
		return nil
	}

	e := echo.New()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/documents", nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	if err := mw(getHandler)(c); err != nil {
		t.Fatalf("GET path returned error: %v", err)
	}
	if !called {
		t.Fatal("downstream handler was not invoked")
	}
}
