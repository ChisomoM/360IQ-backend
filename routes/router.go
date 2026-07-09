package routes

import (
	"backend/handlers"
	internalMiddleware "backend/middleware"
	"backend/modules/accounts"
	"backend/modules/admin"
	"backend/modules/ai"
	"backend/modules/analytics"
	"backend/modules/audit"
	"backend/modules/auth"
	"backend/modules/calendar"
	"backend/modules/chat"
	"backend/modules/dashboard"
	"backend/modules/departments"
	"backend/modules/documents"
	"backend/modules/hr"
	"backend/modules/maker_checker"
	"backend/modules/onboarding"
	"backend/modules/signatures"
	"backend/modules/tenants"
	"backend/modules/workflows"
	config "backend/pkg"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"
	"go.uber.org/zap"
)

// Global to track server startup for diagnostics
var startupTime time.Time

// SetStartupTime records when the server started (called from main.go)
func SetStartupTime(t time.Time) {
	startupTime = t
}

type Router struct {
	Echo   *echo.Echo
	Config *config.Config
	Logger *zap.SugaredLogger
}

func NewRouter(e *echo.Echo, cfg *config.Config, logger *zap.SugaredLogger) *Router {
	return &Router{
		Echo:   e,
		Config: cfg,
		Logger: logger,
	}
}

func (r *Router) Setup(
	authHandler auth.Handler,
	onboardingHandler onboarding.Handler,
	userHandler *handlers.UserHandler,
	documentHandler documents.Handler,
	roleHandler *handlers.RoleHandler,
	analyticsHandler analytics.Handler,
	tenantHandler tenants.Handler,
	auditHandler audit.Handler,
	deptHandler departments.Handler,
	wfHandler workflows.Handler,
	aiHandler ai.Handler,
	signatureHandler signatures.Handler,
	userSignatureHandler *handlers.UserSignatureHandler,
	hrHandler hr.Handler,
	dashboardHandler dashboard.Handler,
	// RBAC Redesign Handlers
	rbacHandler *handlers.RBACHandler,
	permissionHandler *handlers.PermissionHandler,
	userOverrideHandler *handlers.UserOverrideHandler,
	userDepartmentHandler *handlers.UserDepartmentHandler,
	adminUserHandler admin.Handler,
	makerCheckerHandler maker_checker.Handler,
	// AI Chat & Calendar Handlers
	chatHandler chat.Handler,
	calendarOAuthHandler calendar.Handler,
	accountHandler accounts.Handler,
) {
	// Global Middleware
	r.Echo.Use(internalMiddleware.LoggerWithZap(r.Logger.Desugar()))

	allowedOrigins := []string{
		"http://localhost:5173",      // Local dev (Vite)
		"http://localhost:5174",      // Local dev (Vite)
		"http://localhost:5175",      // Local dev (Vite)
		"http://localhost:3082",      // Local dev on port 3082
		"http://localhost:3073",      // Alt local dev
		"http://102.211.186.58:3081", // Dev server on 80 (if nginx proxies from root)
		"http://102.211.186.58:3082", // Dev server frontend
		"http://102.211.186.58",      // Dev server on 80 (if nginx proxies from root)
		"http://35.197.235.41",
		"http://35.197.235.41:8080",
	}
	if r.Config.Env == "production" {
		// In production, add your actual domain
		allowedOrigins = []string{
			"http://102.211.186.58",
			"http://102.211.186.58:3082",
			"http://35.197.235.41",
			"http://35.197.235.41:8080",
			"http://localhost:5173",
			"http://localhost:5174",
			"http://localhost:5175",
			"http://localhost:5176",
			"http://localhost:5177",
			"http://localhost:5178",
		}
	}

	r.Echo.Use(middleware.CORSWithConfig(middleware.CORSConfig{
		AllowOrigins:     allowedOrigins,
		AllowMethods:     []string{echo.GET, echo.POST, echo.PUT, echo.DELETE, echo.OPTIONS, echo.PATCH},
		AllowHeaders:     []string{echo.HeaderOrigin, echo.HeaderContentType, echo.HeaderAccept, echo.HeaderAuthorization},
		AllowCredentials: true,
	}))

	// Basic health check (lightweight)
	r.Echo.GET("/api/v1/health", func(c echo.Context) error {
		return c.JSON(200, map[string]interface{}{
			"status":  "ok",
			"service": "DIMS Backend",
		})
	})

	// Detailed diagnostics endpoint
	r.Echo.GET("/api/v1/ruhealthy", func(c echo.Context) error {
		tenantID := ""
		if v := c.Get("tenantID"); v != nil {
			tenantID = v.(string)
		}
		return c.JSON(200, map[string]interface{}{
			"status":      "ok",
			"service":     "DIMS Backend",
			"tenant":      tenantID,
			"timestamp":   time.Now().UTC(),
			"started_at":  startupTime.UTC(),
			"uptime_secs": int64(time.Since(startupTime).Seconds()),
			"environment": r.Config.Env,
		})
	})

	// Public Routes — protected by IP-based rate limiting to slow down credential
	// stuffing and tenant-enumeration attacks. The auth group is the public surface
	// where unauthenticated traffic can probe the tenants table; capping it here
	// is a precondition for removing the auth-bypass in TenantMiddleware (Task 1.5).
	authRateLimiter := middleware.RateLimiterWithConfig(middleware.RateLimiterConfig{
		Store: middleware.NewRateLimiterMemoryStoreWithConfig(
			middleware.RateLimiterMemoryStoreConfig{
				Rate:      5,               // 5 requests per second sustained
				Burst:     10,              // allow short bursts up to 10
				ExpiresIn: 3 * time.Minute, // forget idle IPs after 3 min
			},
		),
		IdentifierExtractor: func(c echo.Context) (string, error) {
			return c.RealIP(), nil
		},
		ErrorHandler: func(c echo.Context, err error) error {
			return echo.NewHTTPError(500, "rate limiter error")
		},
		DenyHandler: func(c echo.Context, identifier string, err error) error {
			return echo.NewHTTPError(429, "too many requests")
		},
	})
	auth := r.Echo.Group("/api/v1/auth", authRateLimiter)
	r.setupAuthRoutes(auth, authHandler)

	// Protected Routes
	api := r.Echo.Group("/api/v1")
	api.Use(internalMiddleware.JWTMiddleware(r.Config))
	api.Use(internalMiddleware.TenantMiddleware(r.Logger))
	api.Use(internalMiddleware.OnboardingGate())
	// Re-enabled (was disabled because the original implementation placed its
	// `defer recover()` after next(c), so handler panics — notably during
	// multipart uploads — propagated past it. Task 1.3.6 moved the defer to
	// the top of the function, and Task 1.3.5 dropped the NewDB:true that
	// stripped tenant scope from the audit write itself.
	api.Use(internalMiddleware.AuditMiddleware(r.Logger))

	r.setupOnboardingRoutes(api, onboardingHandler)
	r.setupUserRoutes(api, userHandler, authHandler, documentHandler)
	// Applications
	r.setupRoleRoutes(api, roleHandler)
	r.setupAnalyticsRoutes(api, analyticsHandler)
	r.setupDashboardRoutes(api, dashboardHandler)
	r.setupTenantRoutes(api, tenantHandler)
	r.setupAuditRoutes(api, auditHandler)
	r.setupDocumentRoutes(api, documentHandler)
	r.setupDepartmentRoutes(api, deptHandler)
	r.setupWorkflowRoutes(api, wfHandler)
	r.setupAIRoutes(api, aiHandler)
	r.setupSignatureRoutes(api, signatureHandler)
	r.setupHRRoutes(r.Echo.Group("/api/v1"), api, hrHandler)
	r.setupChatRoutes(api, chatHandler)
	r.setupAccountRoutes(api, accountHandler)

	// RBAC Redesign Routes
	r.setupRBACRoutes(api, rbacHandler, permissionHandler, userOverrideHandler, userDepartmentHandler, adminUserHandler, makerCheckerHandler)

	// Google Calendar OAuth Routes
	googleOAuth := r.Echo.Group("/api/v1/auth/google-calendar")
	googleOAuth.GET("/login", calendarOAuthHandler.GoogleLogin, internalMiddleware.JWTMiddleware(r.Config))
	googleOAuth.GET("/callback", calendarOAuthHandler.GoogleCallback)
	googleOAuthProtected := googleOAuth.Group("")
	googleOAuthProtected.Use(internalMiddleware.JWTMiddleware(r.Config))
	googleOAuthProtected.Use(internalMiddleware.TenantMiddleware(r.Logger))
	googleOAuthProtected.DELETE("/disconnect", calendarOAuthHandler.DisconnectGoogleCalendar)
	googleOAuthProtected.GET("/status", calendarOAuthHandler.GetConnectionStatus)

	// ControlHub Routes — Separate from tenant routing, managed globally
	r.setupControlHubRoutes(r.Echo, tenantHandler)
}
