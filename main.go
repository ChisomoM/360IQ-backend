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
	"backend/global"
	"backend/handlers"
	"backend/modules/accounts"
	"backend/modules/captures"
	"backend/modules/contracts"
	"backend/modules/profiles"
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
	"backend/modules/rbac"
	"backend/modules/signatures"
	"backend/modules/tenants"
	"backend/modules/users"
	"backend/modules/workflows"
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

	// Initialize runtime database connection (app role — no BYPASSRLS).
	if err := db.Initialize(cfg, sugar); err != nil {
		sugar.Fatalf("Failed to initialize database: %v", err)
	}
	defer db.Close()

	// Open a separate migration connection (migration role — BYPASSRLS).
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

	// Phase 0: Initialize shared App infrastructure (global across all modules)
	// This holds only infrastructure services (email, upload, config, logger) — never DB.
	app := global.New(cfg, sugar, emailService, uploadService)
	sugar.Info("App infrastructure initialized (email, upload, config, logger)")

	// Inject dependencies into AuthService.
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

	// Phase 2: Analytics module (modular pattern — service receives app, not individual services)
	analyticsHandler := analytics.NewHandler(analytics.NewService(app))

	accountService := accounts.NewService(app)
	accountHandler := accounts.NewHandler(accountService)
	profilesHandler := profiles.NewHandler()

	// CaptureIQ: leads from a form, a card photo, a voice debrief or a note.
	// Unlike the document AI above, this uses only providers whose key is set in
	// the environment, so with none set captures are kept and finished by hand.
	var captureAI captures.AI
	if ai := clients.NewCaptureAI(clients.AIConfig{
		Provider: cfg.AIProvider, GeminiKey: cfg.GeminiApiKey, ClaudeKey: cfg.ClaudeApiKey,
		GeminiModel: captureGeminiModel(cfg), ClaudeModel: "claude-sonnet-4-6",
	}); ai != nil {
		captureAI = ai
	} else {
		sugar.Warn("CaptureIQ: no AI provider key configured; captures will be kept for manual review")
	}
	var captureBlobs captures.BlobStore
	if minioClient != nil && cfg.MinioBucket != "" {
		captureBlobs = &captures.MinioStore{Client: minioClient, Bucket: cfg.MinioBucket}
	}
	captureService := captures.NewService(captureAI, captureBlobs)
	// several environments may share one bucket: CAPTURE_BLOB_PREFIX (for example "uat/") keeps their files, and the orphan sweep, apart
	captureService.KeyPrefix = os.Getenv("CAPTURE_BLOB_PREFIX")
	capturesHandler := captures.NewHandler(captureService)

	// ContractIQ: the contract layer on documents. It reads files with the same AI
	// client as CaptureIQ and from the same storage as the document flow.
	var contractAI contracts.AI
	if captureAI != nil {
		contractAI = captureAI
	}
	var contractFiles contracts.Files
	if minioClient != nil {
		contractFiles = contracts.UploadFiles{Upload: uploadService}
	}
	contractService := contracts.NewService(contractAI, contractFiles, emailService, cfg.FrontendURL)
	contractsHandler := contracts.NewHandler(contractService)

	// Phase 3: Users, RBAC, Auth modules
	// These replace the legacy concrete handler types for auth routes and expose
	// PermissionChecker for future middleware integration.
	authModuleHandler := auth.NewHandler(auth.NewService(app))
	onboardingService := onboarding.NewService(app)
	onboardingHandler := onboarding.NewHandler(onboardingService)
	_ = users.NewHandler(users.NewService(app)) // ready for route migration
	_ = rbac.NewService(app)                    // PermissionChecker available for middleware

	dashboardService := services.NewDashboardService()

	tenantService := services.NewTenantService(cfg, sugar)
	iq360AdminService := services.NewIQ360AdminService(cfg, sugar)
	tenantHandler := handlers.NewTenantHandler(tenantService, iq360AdminService, uploadService, cfg.MinioMetaBucket)
	// API keys come only from configuration; a missing key makes calls fail with ErrNotConfigured.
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

	// Phase 4: Documents, Workflows, Signatures modules (delegation shims)
	// Each wraps the corresponding legacy handler(s); logic migrates in Phase 6.
	documentModuleHandler := documents.NewHandler(documentHandler)
	workflowModuleHandler := workflows.NewHandler(wfHandler)
	signatureModuleHandler := signatures.NewHandler(signatureHandler, userSignatureHandler)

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
	calendarOAuthHandler := handlers.NewCalendarOAuthHandler(googleOAuthService, sugar, cfg.FrontendURL)
	chatHandler := handlers.NewChatHandler(chatService, sugar)

	// Phase 5: Remaining 10 modules (Phase 6: migrating to independent service/handler)
	// Modules with extracted logic use new independent services.
	auditModuleHandler := audit.NewHandler(audit.NewService())
	dashboardModuleHandler := dashboard.NewHandler(dashboard.NewService(dashboardService))
	departmentModuleHandler := departments.NewHandler(deptHandler)
	hrModuleHandler := hr.NewHandler(hrHandler)
	tenantModuleHandler := tenants.NewHandler(tenantHandler)
	aiModuleHandler := ai.NewHandler(aiHandler)
	chatModuleHandler := chat.NewHandler(chatHandler)
	calendarModuleHandler := calendar.NewHandler(calendarOAuthHandler)
	makerCheckerModuleHandler := maker_checker.NewHandler(makerCheckerHandler)
	adminUserModuleHandler := admin.NewHandler(adminUserHandler)

	// Prevent unused variable error until handlers are implemented
	_ = uploadService
	_ = emailService
	_ = authHandler // kept for authService dependencies; routes now use authModuleHandler

	// Run migrations as the migration role so RLS does not block DDL statements.
	if err := db.RunMigrations(migrationDB, sugar); err != nil {
		sugar.Fatalf("Failed to run migrations: %v", err)
	}

	// ProfileIQ: schema tweaks, matching columns and the person-company link backfill.
	if err := profiles.Migrate(migrationDB, sugar); err != nil {
		sugar.Fatalf("Failed to run ProfileIQ migrations: %v", err)
	}
	if err := captures.Migrate(migrationDB); err != nil {
		sugar.Fatalf("Failed to run CaptureIQ migrations: %v", err)
	}
	if err := contracts.Migrate(migrationDB); err != nil {
		sugar.Fatalf("Failed to run ContractIQ migrations: %v", err)
	}

	if err := db.GrantAppRole(migrationDB, cfg.DBAppUsername); err != nil {
		sugar.Fatalf("Failed to grant privileges to the app role: %v", err)
	}

	// Run seeding (In development and staging)
	if cfg.Env == "development" || cfg.Env == "staging" {
		if err := db.Seed(migrationDB, cfg, sugar); err != nil {
			sugar.Warnf("Failed to run seeding: %v", err)
		}
		// Demo companies and people for the default tenant (see modules/profiles/seed_demo.go)
		if cfg.DefaultTenantID != "" {
			if err := profiles.SeedDemo(migrationDB, cfg.DefaultTenantID, sugar); err != nil {
				sugar.Warnf("Failed to seed ProfileIQ demo data: %v", err)
			}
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
		authModuleHandler,
		onboardingHandler,
		userHandler,
		documentModuleHandler,
		roleHandler,
		analyticsHandler,
		tenantModuleHandler,
		auditModuleHandler,
		departmentModuleHandler,
		workflowModuleHandler,
		aiModuleHandler,
		signatureModuleHandler,
		userSignatureHandler,
		hrModuleHandler,
		dashboardModuleHandler,
		// RBAC Redesign Handlers
		rbacHandler,
		permissionHandler,
		userOverrideHandler,
		userDepartmentHandler,
		adminUserModuleHandler,
		makerCheckerModuleHandler,
		// AI Chat & Calendar Handlers
		chatModuleHandler,
		calendarModuleHandler,
		accountHandler,
		profilesHandler,
		capturesHandler,
		contractsHandler,
	)

	// Graceful shutdown
	go func() {
		if err := e.Start(":" + cfg.Port); err != nil {
			sugar.Errorf("Server failed to start: %v", err)
		}
	}()

	// Files of finished captures are deleted by this sweep (failed deletes are retried)
	// and files whose capture row never appeared are cleaned up. Recordings awaiting a
	// transcript are kept.
	sweepCtx, stopSweep := context.WithCancel(context.Background())
	defer stopSweep()
	go func() {
		t := time.NewTicker(10 * time.Minute)
		defer t.Stop()
		for {
			if removed, failed := captureService.PurgeDueMedia(db.GetDB()); removed+failed > 0 {
				sugar.Infof("CaptureIQ media sweep: removed=%d failed=%d", removed, failed)
			}
			if n := captureService.PurgeOrphanBlobs(db.GetDB()); n > 0 {
				sugar.Infof("CaptureIQ orphan files removed: %d", n)
			}
			// ContractIQ: restart readings that stopped, refresh key dates and send due reminders
			if n := contractService.RequeueStale(db.GetDB()); n > 0 {
				sugar.Infof("ContractIQ readings restarted: %d", n)
			}
			if n := contractService.Sweep(db.GetDB()); n > 0 {
				sugar.Infof("ContractIQ reminders created: %d", n)
			}
			select {
			case <-sweepCtx.Done():
				return
			case <-t.C:
			}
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

// captureGeminiModel is the Gemini model for CaptureIQ: AI_MODEL when the provider is Gemini, else the default.
func captureGeminiModel(cfg *config.Config) string {
	if cfg.AIModel != "" && (cfg.AIProvider == "gemini" || cfg.AIProvider == "") {
		return cfg.AIModel
	}
	return "gemini-2.5-flash"
}
