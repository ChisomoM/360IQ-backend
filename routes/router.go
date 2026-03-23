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
	// DEPRECATED (UnionNexus): partnershipHandler is no longer routed.
	partnershipHandler *handlers.PartnershipHandler,
	// DEPRECATED (UnionNexus): referralHandler is no longer routed.
	referralHandler *handlers.ReferralHandler,
	documentHandler *handlers.DocumentHandler,
	approvalHandler *handlers.ApprovalHandler,
	roleHandler *handlers.RoleHandler,
	analyticsHandler *handlers.AnalyticsHandler,
	tenantHandler *handlers.TenantHandler,
	auditHandler *handlers.AuditHandler,
	// DEPRECATED (UnionNexus): blogHandler is no longer routed.
	blogHandler *handlers.BlogHandler,
	// DEPRECATED (UnionNexus): paymentHandler is no longer routed (read-only data only).
	paymentHandler *handlers.PaymentHandler,
	deptHandler *handlers.DepartmentHandler,
	wfHandler *handlers.WorkflowHandler,
	aiHandler *handlers.AIHandler,
	signatureHandler *handlers.SignatureHandler,
	hrHandler *handlers.HRHandler,
) {
	// Global Middleware
	r.Echo.Use(internalMiddleware.LoggerWithZap(r.Logger.Desugar()))

	allowedOrigins := []string{"http://localhost:5173"} // Default Vite dev port
	if r.Config.Env == "production" {
		allowedOrigins = []string{"http://localhost:5173"}
	}

	r.Echo.Use(middleware.CORSWithConfig(middleware.CORSConfig{
		AllowOrigins:     allowedOrigins,
		AllowMethods:     []string{echo.GET, echo.POST, echo.PUT, echo.DELETE, echo.OPTIONS, echo.PATCH},
		AllowHeaders:     []string{echo.HeaderOrigin, echo.HeaderContentType, echo.HeaderAccept, echo.HeaderAuthorization, "X-Tenant-ID"},
		AllowCredentials: true,
	}))
	r.Echo.Use(internalMiddleware.TenantMiddleware(r.Logger))

	// Health check
	r.Echo.GET("/api/v1/health", func(c echo.Context) error {
		tenantID := c.Get("tenantID").(string)
		return c.JSON(200, map[string]interface{}{
			"status":    "ok",
			"service":   "DIMS Backend",
			"tenant":    tenantID,
			"timestamp": time.Now().UTC(),
		})
	})

	// Public Routes
	auth := r.Echo.Group("/api/v1/auth")
	r.setupAuthRoutes(auth, authHandler)

	// Protected Routes
	api := r.Echo.Group("/api/v1")
	api.Use(internalMiddleware.JWTMiddleware(r.Config))
	api.Use(internalMiddleware.AuditMiddleware(r.Logger))

	r.setupUserRoutes(api, userHandler, authHandler, documentHandler)
	// DEPRECATED (UnionNexus): r.setupPartnershipRoutes(api, partnershipHandler)
	// DEPRECATED (UnionNexus): r.setupReferralRoutes(api, referralHandler)
	r.setupApprovalRoutes(api, approvalHandler)
	// Applications
	// DEPRECATED (UnionNexus blog): publicV1 := r.Echo.Group("/api/v1")
	r.setupRoleRoutes(api, roleHandler)
	r.setupAnalyticsRoutes(api, analyticsHandler)
	r.setupTenantRoutes(api, tenantHandler)
	r.setupAuditRoutes(api, auditHandler)
	// DEPRECATED (UnionNexus): r.setupBlogRoutes(api, publicV1, blogHandler)
	// DEPRECATED (UnionNexus): r.setupPaymentRoutes(api, paymentHandler)
	r.setupDocumentRoutes(api, documentHandler)
	r.setupDepartmentRoutes(api, deptHandler)
	r.setupWorkflowRoutes(api, wfHandler)
	r.setupAIRoutes(api, aiHandler)
	r.setupSignatureRoutes(api, signatureHandler)
	r.setupHRRoutes(r.Echo.Group("/api/v1"), api, hrHandler)
}

func (r *Router) setupPaymentRoutes(g *echo.Group, h *handlers.PaymentHandler) {
	SetupPaymentRoutes(g, h)
}
