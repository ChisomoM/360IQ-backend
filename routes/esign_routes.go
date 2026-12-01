package routes

import (
	"time"

	internalMiddleware "backend/middleware"
	"backend/modules/esign"

	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"
)

// SetupESign registers external signing. It is called after Setup and builds
// its own groups, so it adds routes without touching the shared ones.
//
//	documents.sign  sends documents for signature and manages the requests
//	documents.read  sees requests, audit trails and signed files
//
// Every envelope is also checked against its document's access rules.
// The public routes (the signing page) take the link token in POST bodies only,
// never in a URL, and have their own rate limit.
func (r *Router) SetupESign(h *esign.Handler) {
	if h == nil {
		return
	}
	// the same chain as the shared /api/v1 group, scoped to /api/v1/esign
	g := r.Echo.Group("/api/v1/esign",
		internalMiddleware.JWTMiddleware(r.Config),
		internalMiddleware.TenantMiddleware(r.Logger),
		internalMiddleware.OnboardingGate(),
		internalMiddleware.AuditMiddleware(r.Logger),
	)

	send := internalMiddleware.RequirePermission(esign.PermSend)
	view := internalMiddleware.RequirePermission(esign.PermView)

	g.GET("/people", h.People, send)
	g.GET("/contract-signers", h.ContractSigners, send)
	g.GET("/inbox", h.Inbox)
	g.GET("/notifications", h.Notifications)
	g.POST("/notifications/read", h.ReadNotifications)
	g.GET("/envelopes", h.List, view)
	g.POST("/envelopes", h.Create, send)
	g.GET("/envelopes/:id", h.Get, view)
	g.PUT("/envelopes/:id", h.Update, send)
	g.DELETE("/envelopes/:id", h.Delete, send)
	g.POST("/envelopes/:id/send", h.Send, send)
	g.POST("/envelopes/:id/remind", h.Remind, send)
	g.POST("/envelopes/:id/cancel", h.Cancel, send)
	g.POST("/envelopes/:id/restart", h.Restart, send)
	g.POST("/envelopes/:id/recipients/:rid/resend", h.Resend, send)
	g.POST("/envelopes/:id/recipients/:rid/replace", h.Replace, send)
	g.GET("/envelopes/:id/audit", h.Audit, view)
	g.GET("/envelopes/:id/file", h.File, view)
	// a signed-in recipient signs from inside 360IQ; the service checks it is them
	g.POST("/envelopes/:id/recipients/:rid/session", h.SignInApp)

	limit := middleware.RateLimiterWithConfig(middleware.RateLimiterConfig{
		Store: middleware.NewRateLimiterMemoryStoreWithConfig(middleware.RateLimiterMemoryStoreConfig{
			Rate: 3, Burst: 20, ExpiresIn: 5 * time.Minute,
		}),
		IdentifierExtractor: func(c echo.Context) (string, error) { return c.RealIP(), nil },
		ErrorHandler:        func(c echo.Context, err error) error { return echo.NewHTTPError(500, "rate limiter error") },
		DenyHandler:         func(c echo.Context, id string, err error) error { return echo.NewHTTPError(429, "too many requests") },
	})
	p := r.Echo.Group("/api/v1/public/esign", limit, middleware.BodyLimit("3M"))
	p.POST("/open", h.PublicOpen)
	p.POST("/code", h.PublicCode)
	p.POST("/verify", h.PublicVerify)
	p.POST("/view", h.PublicView)
	p.POST("/document", h.PublicDocument)
	p.POST("/sign", h.PublicSign)
	p.POST("/approve", h.PublicApprove)
	p.POST("/decline", h.PublicDecline)
	p.POST("/copy", h.PublicCopy)
	p.POST("/check", h.PublicCheck)
}
