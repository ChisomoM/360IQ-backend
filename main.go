package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"backend/db"
	"backend/external/clients"
	"backend/global"
	"backend/handlers"
	"backend/internal/llm"
	"backend/internal/stt"
	"backend/modules/accounts"
	"backend/modules/admin"
	"backend/modules/agents"
	"backend/modules/agents/tools"
	"backend/modules/docknow"
	"backend/modules/contracts"
	"backend/modules/deals"
	dealsdemo "backend/modules/deals/demo"
	"backend/modules/esign"
	"backend/modules/profiles"
	"backend/modules/proposals"
	"backend/modules/research"
	"backend/modules/admin"
	"backend/modules/ai"
	"backend/modules/analytics"
	"backend/modules/audit"
	"backend/modules/auth"
	"backend/modules/calendar"
	"backend/modules/captures"
	"backend/modules/chat"
	"backend/modules/contracts"
	"backend/modules/dashboard"
	"backend/modules/deals"
	dealsdemo "backend/modules/deals/demo"
	"backend/modules/departments"
	"backend/modules/docknow"
	"backend/modules/documents"
	"backend/modules/hr"
	"backend/modules/maker_checker"
	"backend/modules/onboarding"
	"backend/modules/profiles"
	"backend/modules/proposals"
	"backend/modules/rbac"
	"backend/modules/research"
	"backend/modules/signatures"
	"backend/modules/tenants"
	"backend/modules/users"
	"backend/modules/workflows"
	config "backend/pkg"
	"backend/routes"
	"backend/services"

	"github.com/google/uuid"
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

	// Tenant ids must be UUIDs: agent runs refuse anything else.
	if cfg.DefaultTenantID != "" {
		if _, err := uuid.Parse(cfg.DefaultTenantID); err != nil {
			sugar.Warnf("DEFAULT_TENANT_ID %q is not a UUID: agent runs will not start for this tenant", cfg.DefaultTenantID)
		}
	}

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

	roleService := services.NewRoleService()
	roleHandler := handlers.NewRoleHandler(roleService)

	wfService := services.NewWorkflowService(emailService)
	wfHandler := handlers.NewWorkflowHandler(wfService)

	// Phase 2: Analytics module (modular pattern — service receives app, not individual services)
	analyticsHandler := analytics.NewHandler(analytics.NewService(app))

	accountService := accounts.NewService(app)
	accountHandler := accounts.NewHandler(accountService)
	profilesHandler := profiles.NewHandler()

	// Claude provider port (internal/llm): one client for every AI feature, with
	// the cost ledger, the price table and the model roles. With no key set,
	// calls fail with a not_configured error and features degrade to manual work.
	roles := llm.RolesFromEnv(os.Getenv)
	// Traced adds OpenTelemetry spans; with no exporter configured they go nowhere.
	llmClient := llm.Traced(llm.NewAnthropic(llm.AnthropicConfig{
		APIKey:     cfg.ClaudeApiKey,
		BaseURL:    cfg.ClaudeBaseURL,
		Timeout:    time.Duration(intOr(cfg.ClaudeTimeoutSecs, 90)) * time.Second,
		MaxRetries: intOr(cfg.ClaudeMaxRetries, 2),
	}, llm.NewDBLedger(db.GetDB(), sugar), llm.NewStaticPrices(sugar), roles), roles)
	if llmClient.Configured() {
		sugar.Infof("Claude configured (loop=%s extract=%s classify=%s)", roles.Loop, roles.Extract, roles.Classify)
	} else {
		sugar.Warn("CLAUDE_API_KEY not set: AI features are unavailable and captures are kept for manual review")
	}

	// Speech-to-text: self-hosted Whisper. Pass an untyped nil when not configured
	// so captures sees "no transcriber" rather than a nil pointer in an interface.
	var transcriber stt.Transcriber
	if cfg.WhisperBaseURL != "" {
		transcriber = stt.NewWhisper(stt.WhisperConfig{BaseURL: cfg.WhisperBaseURL, Model: cfg.WhisperModel, APIKey: cfg.WhisperAPIKey})
	} else {
		sugar.Warn("WHISPER_BASE_URL not set: voice captures are unavailable")
	}

	// CaptureIQ: leads from a form, a card photo, a voice debrief or a note.
	var captureBlobs captures.BlobStore
	if minioClient != nil && cfg.MinioBucket != "" {
		captureBlobs = &captures.MinioStore{Client: minioClient, Bucket: cfg.MinioBucket}
	}
	captureService := captures.NewService(llmClient, transcriber, captureBlobs)
	// several environments may share one bucket: CAPTURE_BLOB_PREFIX (for example "uat/") keeps their files, and the orphan sweep, apart
	captureService.KeyPrefix = os.Getenv("CAPTURE_BLOB_PREFIX")
	capturesHandler := captures.NewHandler(captureService)

	// ContractIQ: the contract layer on documents. It reads files with the same AI
	// client as CaptureIQ and from the same storage as the document flow.
	contractAI := contracts.NewClaudeAI(llmClient)
	var contractFiles contracts.Files
	if minioClient != nil {
		contractFiles = contracts.UploadFiles{Upload: uploadService}
	}
	contractService := contracts.NewService(contractAI, contractFiles, emailService, cfg.FrontendURL)
	contractsHandler := contracts.NewHandler(contractService)

	// Deals: the deal record, stages and gates, committee, history and won-deal signals.
	// ContractIQ and CaptureIQ see deals only through deals.Access.
	deals.Register()
	contractService.Deals = deals.Access{}
	captureService.Deals = deals.Access{}
	dealsHandler := deals.NewHandler()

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
	aiService := services.NewAIService(llmClient, roles)
	extractionService := services.NewExtractionService(minioClient, cfg)
	aiHandler := handlers.NewAIHandler(documentService, extractionService, aiService)

	// Document knowledge: stored page text, full-text search, access-checked reads.
	var docFiles docknow.FileReader
	if minioClient != nil {
		docFiles = docknow.NewMinioReader(minioClient)
	}
	docknowService := &docknow.Service{LLM: llmClient, Models: roles, Extractor: extractionService, Files: docFiles}
	// Text that needs no AI is extracted as soon as a file is uploaded.
	documentHandler.OnFileStored = func(tenantID string, documentID uuid.UUID) {
		docknowService.ExtractInBackground(db.GetDB(), tenantID, documentID, sugar)
	}

	// Proposals: AI suggestions that a person edits, approves or denies.
	proposalService := &proposals.Service{
		Sources: []proposals.SourceText{proposals.SourcesByKind{
			proposals.EvidenceWeb:      proposals.StepSource{},
			proposals.EvidenceDocument: docknowService,
		}},
		HasPermission: proposals.CheckPermission,
	}
	proposalsHandler := proposals.NewHandler(proposalService)

	// Agent runtime: durable runs on River. The shared read tools are registered
	// here; features register their agents and propose tools.
	agentRegistry := agents.NewRegistry()
	if err := tools.Register(agentRegistry, tools.Deps{Documents: docknowService}); err != nil {
		sugar.Fatalf("Failed to register agent tools: %v", err)
	}
	agentEngine := &agents.Engine{
		Registry:      agentRegistry,
		LLM:           llmClient,
		Models:        roles,
		Proposals:     proposalService,
		HasPermission: proposals.CheckPermission,
	}

	// ResearchIQ: the company research agent, its propose tools and the hooks
	// that apply approved suggestions. Settings are the RESEARCH_* names.
	researchConfig, err := research.ConfigFromEnv(os.Getenv)
	if err != nil {
		sugar.Fatalf("Research settings: %v", err)
	}
	researchService := research.New(researchConfig, agentEngine)
	if err := researchService.Register(); err != nil {
		sugar.Fatalf("Failed to register research: %v", err)
	}
	// Research starts by itself for a new company, however it was created, and
	// for the company of a confirmed capture.
	profilesHandler.OnCompanyCreated = researchService.OnCompanyCreated
	accountHandler.SetOnCompanyCreated(researchService.OnCompanyCreated)
	captureService.OnCompanyCaptured = researchService.OnCompanyCaptured
	researchHandler := research.NewHandler(researchService)

	signatureService := services.NewSignatureService(emailService)
	signatureHandler := handlers.NewSignatureHandler(signatureService)
	userSignatureService := services.NewUserSignatureService()
	userSignatureHandler := handlers.NewUserSignatureHandler(userSignatureService)

	// Phase 4: Documents, Workflows, Signatures modules (delegation shims)
	// Each wraps the corresponding legacy handler(s); logic migrates in Phase 6.
	documentModuleHandler := documents.NewHandler(documentHandler)
	workflowModuleHandler := workflows.NewHandler(wfHandler)
	signatureModuleHandler := signatures.NewHandler(signatureHandler, userSignatureHandler)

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
	departmentModuleHandler := departments.NewHandler()
	hrModuleHandler := hr.NewHandler()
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
	// AI cost ledger (ai_calls).
	if err := llm.Migrate(migrationDB); err != nil {
		sugar.Fatalf("Failed to run AI ledger migrations: %v", err)
	}
	// Agent runs and steps, plus River's own tables. Must run before GrantAppRole.
	if err := agents.Migrate(context.Background(), migrationDB, ""); err != nil {
		sugar.Fatalf("Failed to run agent runtime migrations: %v", err)
	}
	if err := proposals.Migrate(migrationDB); err != nil {
		sugar.Fatalf("Failed to run proposals migrations: %v", err)
	}
	if err := docknow.Migrate(migrationDB); err != nil {
		sugar.Fatalf("Failed to run document knowledge migrations: %v", err)
	}
	if err := contracts.Migrate(migrationDB); err != nil {
		sugar.Fatalf("Failed to run ContractIQ migrations: %v", err)
	}
	if err := research.Migrate(migrationDB); err != nil {
		sugar.Fatalf("Failed to run ResearchIQ migrations: %v", err)
	}
	if err := deals.Migrate(migrationDB); err != nil {
		sugar.Fatalf("Failed to run deal migrations: %v", err)
	}
	if err := esign.Migrate(migrationDB); err != nil {
		sugar.Fatalf("Failed to run e-signature migrations: %v", err)
	}
	if err := departments.Migrate(migrationDB); err != nil {
		sugar.Fatalf("Failed to run department migrations: %v", err)
	}
	if err := hr.Migrate(migrationDB); err != nil {
		sugar.Fatalf("Failed to run HR migrations: %v", err)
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
			// Demo deals on the demo companies (see modules/deals/demo)
			if err := dealsdemo.Seed(migrationDB, cfg.DefaultTenantID, sugar); err != nil {
				sugar.Warnf("Failed to seed demo deals: %v", err)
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
		proposalsHandler,
		researchHandler,
		contractsHandler,
		dealsHandler,
	)

	// External signing: send documents and contracts for signature to anyone,
	// with or without a 360IQ account (docs/EXTERNAL_SIGNING.md).
	esignService := esign.NewService(db.GetDB(), esign.UploadFiles{Upload: uploadService}, esign.EmailMailer{Email: emailService},
		esign.DocumentVersions{Docs: documentService}, contractService,
		esign.NewKeys(cfg.JWTSecret, cfg.ESignSealKeyID, cfg.ESignSealKey, cfg.ESignSealOldKeys), cfg.FrontendURL)
	if days := intOr(cfg.ESignRetentionDays, 0); days > 0 {
		esignService.KeepCompleted = time.Duration(days) * 24 * time.Hour
	}
	if days := intOr(cfg.ESignRetentionOpen, 0); days > 0 {
		esignService.KeepIncomplete = time.Duration(days) * 24 * time.Hour
	}
	if !esignService.Keys.CanSeal() {
		sugar.Warn("ESIGN_SEAL_KEY is not set (16+ characters): documents cannot be sent for signature until it is")
	}
	router.SetupESign(esign.NewHandler(esignService))

	// Background work runs on River: agent runs, the reaper and periodic sweeps.
	// One research report is five section runs at once and then the brief, so
	// the limits leave room for that beside other work.
	if err := agentEngine.OpenQueue(context.Background(), db.GetDB(), agents.QueueConfig{MaxWorkers: 6, PerTenantLimit: 3}); err != nil {
		sugar.Fatalf("Failed to open the agent queue: %v", err)
	}
	// Files of finished captures are deleted by this sweep (failed deletes are retried)
	// and files whose capture row never appeared are cleaned up. Recordings awaiting a
	// transcript are kept.
	if err := agentEngine.Periodic("captures.media_sweep", 10*time.Minute, func(ctx context.Context) error {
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
			// E-signature: expiry, warnings, reminders, unfinished completions, retention
			if r := esignService.Sweep(db.GetDB()); r != (esign.SweepResult{}) {
				sugar.Infof("E-signature sweep: %+v", r)
			}
		return nil
	}); err != nil {
		sugar.Fatalf("Failed to register the media sweep: %v", err)
	}
	// Captures are read in the background, so saving one returns at once.
	if err := agentEngine.HandleTask(captures.TaskName, agents.TaskOptions{}, func(ctx context.Context, t agents.Task) error {
		return captureService.ProcessTask(ctx, db.GetDB(), t.TenantID, t.Key, t.Delivery)
	}); err != nil {
		sugar.Fatalf("Failed to register capture processing: %v", err)
	}
	captureService.Dispatch = agentEngine.TaskQueue(captures.TaskName)
	// E-signature completion (seal, new version, contract, copies) runs once per envelope.
	if err := agentEngine.HandleTask(esign.CompleteTask, agents.TaskOptions{Timeout: 5 * time.Minute}, func(ctx context.Context, t agents.Task) error {
		id, err := uuid.Parse(t.Key)
		if err != nil {
			return nil
		}
		return esignService.Complete(db.GetDB(), t.TenantID, id)
	}); err != nil {
		sugar.Fatalf("Failed to register e-signature completion: %v", err)
	}
	esignService.Queue = agentEngine.TaskQueue(esign.CompleteTask)
	if err := agentEngine.StartWorkers(context.Background()); err != nil {
		sugar.Fatalf("Failed to start agent workers: %v", err)
	}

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
	// Let running agent jobs finish (or be cancelled) before the pool closes.
	workerCtx, cancelWorkers := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancelWorkers()
	if err := agentEngine.StopWorkers(workerCtx); err != nil {
		sugar.Errorf("Agent workers did not stop cleanly: %v", err)
	}

	sugar.Info("Server exited")
}

// intOr parses an integer setting, returning def when it is empty or invalid.
func intOr(s string, def int) int {
	if n, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
		return n
	}
	return def
}
