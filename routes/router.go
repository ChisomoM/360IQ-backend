package routes

import (
	"backend/handlers"
	internalMiddleware "backend/middleware"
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
	authHandler *handlers.AuthHandler,
	userHandler *handlers.UserHandler,
	documentHandler *handlers.DocumentHandler,
	roleHandler *handlers.RoleHandler,
	analyticsHandler *handlers.AnalyticsHandler,
	tenantHandler *handlers.TenantHandler,
	auditHandler *handlers.AuditHandler,
	deptHandler *handlers.DepartmentHandler,
	wfHandler *handlers.WorkflowHandler,
	aiHandler *handlers.AIHandler,
	signatureHandler *handlers.SignatureHandler,
	hrHandler *handlers.HRHandler,
	dashboardHandler *handlers.DashboardHandler,
	// RBAC Redesign Handlers
	rbacHandler *handlers.RBACHandler,
	permissionHandler *handlers.PermissionHandler,
	userOverrideHandler *handlers.UserOverrideHandler,
	userDepartmentHandler *handlers.UserDepartmentHandler,
	adminUserHandler *handlers.AdminUserHandler,
	makerCheckerHandler *handlers.MakerCheckerHandler,
	// AI Chat & Calendar Handlers
	chatHandler *handlers.ChatHandler,
	calendarOAuthHandler *handlers.CalendarOAuthHandler,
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
		AllowHeaders:     []string{echo.HeaderOrigin, echo.HeaderContentType, echo.HeaderAccept, echo.HeaderAuthorization, "X-Tenant-ID"},
		AllowCredentials: true,
	}))
	r.Echo.Use(internalMiddleware.JWTClaimsExtractor(r.Config))
	r.Echo.Use(internalMiddleware.TenantMiddleware(r.Logger))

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
			"status":       "ok",
			"service":      "DIMS Backend",
			"tenant":       tenantID,
			"timestamp":    time.Now().UTC(),
			"started_at":   startupTime.UTC(),
			"uptime_secs":  int64(time.Since(startupTime).Seconds()),
			"environment":  r.Config.Env,
		})
	})

	// Public Routes
	auth := r.Echo.Group("/api/v1/auth")
	r.setupAuthRoutes(auth, authHandler)

	// Protected Routes
	api := r.Echo.Group("/api/v1")
	api.Use(internalMiddleware.JWTMiddleware(r.Config))
	// Temporarily disabled to avoid runtime panics during uploads.
	// Re-enable once audit path is fully stabilized.
	// api.Use(internalMiddleware.AuditMiddleware(r.Logger))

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
