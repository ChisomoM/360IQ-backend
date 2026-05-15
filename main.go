package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"backend/db"
	"backend/external/clients"
	"backend/handlers"
	config "backend/pkg"
	"backend/routes"
	"backend/services"

	"github.com/labstack/echo/v4"
	"go.uber.org/zap"
)

// Global startup time for diagnostics
var serverStartTime time.Time

func main() {
	serverStartTime = time.Now()
	// Initialize structured logger
	logger, err := zap.NewProduction()
	if err != nil {
		log.Fatalf("Failed to initialize logger: %v", err)
	}
	defer logger.Sync()
	sugar := logger.Sugar()

	// Load configuration
	cfg, err := config.Load()
	if err != nil {
		sugar.Fatalf("Failed to load configuration: %v", err)
	}
	if err := cfg.Validate(); err != nil {
		sugar.Fatalf("Configuration validation failed: %v", err)
	}

	// Initialize runtime database connection (dims_app_user — no BYPASSRLS).
	if err := db.Initialize(cfg, sugar); err != nil {
		sugar.Fatalf("Failed to initialize database: %v", err)
	}
	defer db.Close()

	// Open a separate migration connection (dims_migration_user — BYPASSRLS).
	// Only used for schema migrations and seeding at startup; closed immediately after.
	migrationDB, err := db.ConnectMigrationDB(cfg, sugar)
	if err != nil {
		sugar.Fatalf("Failed to connect migration database: %v", err)
	}
	defer func() {
		if sqlDB, err := migrationDB.DB(); err == nil {
			sqlDB.Close()
		}
	}()

	// Initialize MinIO
	minioClient := db.GetMinClient(cfg)
	if minioClient == nil {
		sugar.Warn("MinIO client not initialized (check configuration)")
	} else {
		sugar.Info("MinIO client initialized")
	}

	// Public MinIO client for presigned URL generation (uses MINIO_SERVER_URL).
	// Optional — nil is fine, UploadService falls back to the internal client.
	minioPublicClient := db.GetMinPublicClient(cfg)

	// Initialize Services
	uploadService := services.NewUploadService(minioClient, minioPublicClient, cfg)
	emailService := services.NewEmailService(cfg)

	// Inject dependencies into AuthService.
	// Note: We need a way to pass the *current* tenant DB to AuthService for each request,
	// or AuthService needs to handle Tenant DB resolving.
	// CURRENT ARCHITECTURE LIMITATION:
	// The services are initialized once at startup, but Tenant DBs are dynamic per request.
	// SOLUTION:
	// 1. Handlers should resolve TenantDB from Context and pass it to Service methods?
	// 2. OR Valid for Monolith: AuthService takes DB in method calls?
	// 3. OR Scoped instantiation in Handler?
	//
	// Given the existing pattern in `db.Seed` where DB is passed:
	// Let's modify AuthService to accept DB in methods or create instances per request?
	//
	// DECISION: Make AuthService stateless regarding DB, pass DB to methods OR
	// Make NewAuthService take a "DB Provider" function?
	//
	// Actually, `internal/middleware/tenant.go` sets the db in context.
	// Let's refactor `AuthService` to NOT take `db` in struct, but accept `*gorm.DB` in methods?
	// OR for now, since we are doing a "Phase 2" migration, let's keep it simple:
	// Initialize AuthService with nil DB and rely on handlers to set it?
	// No, that's messy.
	//
	// Alternative: `Handler` calls `db.GetTenantDB(c)` and passes it to `Service`?
	// Yes, that is the cleanest way for multi-tenancy.
	//
	// Checking `AuthService` implementation... it currently takes `db *gorm.DB` in struct.
	// I will update `AuthService` to be request-scoped OR change methods to accept DB.
	//
	// Let's instantiate `AuthService` inside the handler for now, or pass DB to methods.
	// Since I already wrote `AuthService` with `db` struct field,
	// authService methods should ideally resolve TenantDB from Context.

	// Initialize Auth Components
	pdfService := services.NewPDFService()
	documentService := services.NewDocumentService()
	userService := services.NewUserService()

	authService := services.NewAuthService(cfg, emailService, uploadService, sugar)
	authHandler := handlers.NewAuthHandler(authService, userService, sugar)
	userHandler := handlers.NewUserHandler(userService, pdfService)

	documentHandler := handlers.NewDocumentHandler(documentService, uploadService)
	deptService := services.NewDepartmentService()
	deptHandler := handlers.NewDepartmentHandler(deptService)

	roleService := services.NewRoleService()
	roleHandler := handlers.NewRoleHandler(roleService)

	wfService := services.NewWorkflowService(emailService)
	wfHandler := handlers.NewWorkflowHandler(wfService)

	analyticsService := services.NewAnalyticsService()
	analyticsHandler := handlers.NewAnalyticsHandler(analyticsService)

	dashboardService := services.NewDashboardService()
	dashboardHandler := handlers.NewDashboardHandler(dashboardService)

	tenantService := services.NewTenantService(cfg, sugar)
	AvecAdminService := services.NewAvecAdminService(cfg, sugar)
	tenantHandler := handlers.NewTenantHandler(tenantService, AvecAdminService, uploadService)

	auditHandler := handlers.NewAuditHandler()

	// AI Stack — Claude is primary, Gemini is automatic fallback.
	// Keys are hardcoded in the client constructors for testing; env vars override them.
	// AIModel in .env only applies to Gemini; Claude always uses its own default model.
	claudeModel := "claude-sonnet-4-6"
	geminiModel := "gemini-2.5-flash"
	if cfg.AIModel != "" && (cfg.AIProvider == "gemini" || cfg.AIProvider == "") {
		geminiModel = cfg.AIModel
	}

	claudeClient := clients.NewClaudeClient(cfg.ClaudeApiKey, claudeModel)
	geminiClient := clients.NewGeminiClient(cfg.GeminiApiKey, geminiModel)
	aiService := services.NewAIService(services.NewFallbackClient(claudeClient, geminiClient))
	sugar.Infof("AI service initialised (primary=claude/%s fallback=gemini/%s)", claudeModel, geminiModel)
	extractionService := services.NewExtractionService(minioClient, cfg)
	aiHandler := handlers.NewAIHandler(documentService, extractionService, aiService)

	signatureService := services.NewSignatureService(emailService)
	signatureHandler := handlers.NewSignatureHandler(signatureService)
	userSignatureService := services.NewUserSignatureService()
	userSignatureHandler := handlers.NewUserSignatureHandler(userSignatureService)

	hrService := services.NewHRService()
	hrHandler := handlers.NewHRHandler(hrService)

	// RBAC Redesign Services and Handlers
	rbacService := services.NewRBACService()
	permissionService := services.NewPermissionService()
	userOverrideService := services.NewUserOverrideService()
	userDepartmentService := services.NewUserDepartmentService()
	makerCheckerService := services.NewMakerCheckerService()
	adminUserService := services.NewAdminUserService(rbacService)

	rbacHandler := handlers.NewRBACHandler(rbacService, permissionService)
	permissionHandler := handlers.NewPermissionHandler(permissionService)
	userOverrideHandler := handlers.NewUserOverrideHandler(userOverrideService, permissionService)
	userDepartmentHandler := handlers.NewUserDepartmentHandler(userDepartmentService)
	adminUserHandler := handlers.NewAdminUserHandler(adminUserService, rbacService)
	makerCheckerHandler := handlers.NewMakerCheckerHandler(makerCheckerService)

	// Google Calendar OAuth and Chat Services
	googleOAuthService := services.NewGoogleOAuthService(cfg, sugar)
	googleCalendarClient := clients.NewGoogleCalendarClient(googleOAuthService.GetOAuth2Config(), sugar)
	chatService := services.NewChatService(documentService, aiService, extractionService, googleOAuthService, googleCalendarClient, sugar)

	// Handlers for Google Calendar and Chat
	calendarOAuthHandler := handlers.NewCalendarOAuthHandler(googleOAuthService, sugar)
	chatHandler := handlers.NewChatHandler(chatService, sugar)

	// Prevent unused variable error until handlers are implemented
	_ = uploadService
	_ = emailService
	_ = authHandler // Prevent unused variable error

	// Run migrations as dims_migration_user so RLS does not block DDL statements.
	if err := db.RunMigrations(migrationDB, sugar); err != nil {
		sugar.Fatalf("Failed to run migrations: %v", err)
	}

	// Run seeding (In development and staging)
	if cfg.Env == "development" || cfg.Env == "staging" {
		if err := db.Seed(migrationDB, cfg, sugar); err != nil {
			sugar.Warnf("Failed to run seeding: %v", err)
		}
	}

	// Initialize Echo server
	e := echo.New()
	e.HideBanner = true
	// e.Logger = echo.WrapLogger(logger) // Not available in v4, and we use Zap middleware anyway

	// Initialize Router and set startup time for diagnostics
	routes.SetStartupTime(serverStartTime)
	router := routes.NewRouter(e, cfg, sugar)
	router.Setup(
		authHandler,
		userHandler,
		documentHandler,
		roleHandler,
		analyticsHandler,
		tenantHandler,
		auditHandler,
		deptHandler,
		wfHandler,
		aiHandler,
		signatureHandler,
		userSignatureHandler,
		hrHandler,
		dashboardHandler,
		// RBAC Redesign Handlers
		rbacHandler,
		permissionHandler,
		userOverrideHandler,
		userDepartmentHandler,
		adminUserHandler,
		makerCheckerHandler,
		// AI Chat & Calendar Handlers
		chatHandler,
		calendarOAuthHandler,
	)

	// Graceful shutdown
	go func() {
		if err := e.Start(":" + cfg.Port); err != nil {
			sugar.Errorf("Server failed to start: %v", err)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	sugar.Info("Shutting down server...")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := e.Shutdown(ctx); err != nil {
		sugar.Errorf("Server forced to shutdown: %v", err)
	}

	sugar.Info("Server exited")
}
