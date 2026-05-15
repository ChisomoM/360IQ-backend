package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/labstack/echo/v4"
	"go.uber.org/zap"
)

// These tests cover the rejection branches of TenantMiddleware that fire
// before the DB-existence check, so they can run without a live Postgres.
// The DB-touching path (tenant existence, scope binding) is left for an
// integration test against a two-tenant fixture.

type tenantMWResult struct {
	rec     *httptest.ResponseRecorder
	err     error
	nextHit bool
}

// runTenantMiddleware simulates TenantMiddleware with the given context tenant_id
// (normally set by JWTMiddleware) and request path.
func runTenantMiddleware(t *testing.T, path string, ctxTenantID string) tenantMWResult {
	t.Helper()
	logger := zap.NewNop().Sugar()

	called := false
	next := func(c echo.Context) error {
		called = true
		return c.NoContent(http.StatusOK)
	}

	e := echo.New()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	c := e.NewContext(req, rec)

	// Simulate JWTMiddleware having already set the tenant_id in context.
	if ctxTenantID != "" {
		c.Set("tenant_id", ctxTenantID)
	}

	err := TenantMiddleware(logger)(next)(c)
	return tenantMWResult{rec: rec, err: err, nextHit: called}
}

func TestTenantMiddleware_HealthBypass(t *testing.T) {
	res := runTenantMiddleware(t, "/api/v1/health", "")
	if res.err != nil {
		t.Fatalf("health endpoint should pass through, got err: %v", res.err)
	}
	if !res.nextHit {
		t.Fatal("health endpoint did not invoke next")
	}
}

func TestTenantMiddleware_ControlHubBypass(t *testing.T) {
	for _, path := range []string{"/api/v1/controlhub/clients", "/controlhub/auth/login"} {
		t.Run(path, func(t *testing.T) {
			res := runTenantMiddleware(t, path, "")
			if res.err != nil {
				t.Fatalf("ControlHub path %q should pass through, got err: %v", path, res.err)
			}
			if !res.nextHit {
				t.Fatalf("ControlHub path %q did not invoke next", path)
			}
		})
	}
}

func TestTenantMiddleware_MissingTenantIDReturns401(t *testing.T) {
	// No tenant_id in context (JWT not present / not yet parsed) → 401.
	res := runTenantMiddleware(t, "/api/v1/users", "")
	if res.nextHit {
		t.Fatal("missing tenant_id should not reach next handler")
	}
	httpErr, ok := res.err.(*echo.HTTPError)
	if !ok {
		t.Fatalf("expected echo.HTTPError, got %T: %v", res.err, res.err)
	}
	if httpErr.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", httpErr.Code)
	}
}
