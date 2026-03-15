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

func main() {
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

	// Initialize database connections
	if err := db.Initialize(cfg, sugar); err != nil {
		sugar.Fatalf("Failed to initialize database: %v", err)
	}
	defer db.Close()

	// Initialize MinIO
	minioClient := db.GetMinClient(cfg)
	if minioClient == nil {
		sugar.Warn("MinIO client not initialized (check configuration)")
	} else {
		sugar.Info("MinIO client initialized")
	}

	// Initialize Services
	uploadService := services.NewUploadService(minioClient, cfg)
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
	approvalService := services.NewApprovalService()
	userService := services.NewUserService(approvalService)
	// appService := services.NewApplicationService(emailService, approvalService)
	partnershipService := services.NewPartnershipService(approvalService)
	referralService := services.NewReferralService()
	authService := services.NewAuthService(cfg, emailService, uploadService, approvalService, sugar)
	authHandler := handlers.NewAuthHandler(authService, userService, sugar)
	userHandler := handlers.NewUserHandler(userService, pdfService)
	partnershipHandler := handlers.NewPartnershipHandler(partnershipService)
	referralHandler := handlers.NewReferralHandler(referralService)
	documentHandler := handlers.NewDocumentHandler(documentService, uploadService)
	deptService := services.NewDepartmentService()
	deptHandler := handlers.NewDepartmentHandler(deptService)
	approvalHandler := handlers.NewApprovalHandler(approvalService)

	roleService := services.NewRoleService()
	roleHandler := handlers.NewRoleHandler(roleService)

	paymentService := services.NewPaymentService()
	paymentHandler := handlers.NewPaymentHandler(paymentService)

	wfService := services.NewWorkflowService()
	wfHandler := handlers.NewWorkflowHandler(wfService)

	analyticsService := services.NewAnalyticsService()
	analyticsHandler := handlers.NewAnalyticsHandler(analyticsService)

	tenantService := services.NewTenantService(cfg, sugar)
	tenantHandler := handlers.NewTenantHandler(tenantService)

	auditHandler := handlers.NewAuditHandler()

	blogService := services.NewBlogService()
	blogHandler := handlers.NewBlogHandler(blogService)

	// AI Stack — provider selected by AI_PROVIDER env var ("gemini" or "openai").
	// Defaults to gemini if GEMINI_API_KEY is set, openai if OPENAI_API_KEY is set.
	var aiService *services.AIService
	switch {
	case cfg.AIProvider == "gemini" || (cfg.AIProvider == "" && cfg.GeminiApiKey != ""):
		aiModel := cfg.AIModel
		if aiModel == "" {
			aiModel = "gemini-2.0-flash"
		}
		geminiClient := clients.NewGeminiClient(cfg.GeminiApiKey, aiModel)
		aiService = services.NewAIService(geminiClient)
		sugar.Infof("AI service initialised (provider=gemini model=%s)", aiModel)
	case cfg.AIProvider == "openai" || (cfg.AIProvider == "" && cfg.OpenAIApiKey != ""):
		aiModel := cfg.AIModel
		if aiModel == "" {
			aiModel = "gpt-4o-mini"
		}
		openaiClient := clients.NewOpenAIClient(cfg.OpenAIApiKey, aiModel, sugar)
		aiService = services.NewAIService(openaiClient)
		sugar.Infof("AI service initialised (provider=openai model=%s)", aiModel)
	default:
		sugar.Warn("No AI provider configured — set GEMINI_API_KEY or OPENAI_API_KEY in .env. AI endpoints will return 503.")
	}
	extractionService := services.NewExtractionService(minioClient, cfg)
	aiHandler := handlers.NewAIHandler(documentService, extractionService, aiService)

	signatureService := services.NewSignatureService(emailService)
	signatureHandler := handlers.NewSignatureHandler(signatureService)

	// Prevent unused variable error until handlers are implemented
	_ = uploadService
	_ = emailService
	_ = authHandler // Prevent unused variable error

	// Run migrations
	if err := db.RunMigrations(sugar); err != nil {
		sugar.Fatalf("Failed to run migrations: %v", err)
	}

	// Run seeding (In development and staging)
	if cfg.Env == "development" || cfg.Env == "staging" {
		if err := db.Seed(cfg, sugar); err != nil {
			sugar.Warnf("Failed to run seeding: %v", err)
		}
	}

	// Initialize Echo server
	e := echo.New()
	e.HideBanner = true
	// e.Logger = echo.WrapLogger(logger) // Not available in v4, and we use Zap middleware anyway

	// Initialize Router
	router := routes.NewRouter(e, cfg, sugar)
	router.Setup(authHandler, userHandler, partnershipHandler, referralHandler, documentHandler, approvalHandler, roleHandler, analyticsHandler, tenantHandler, auditHandler, blogHandler, paymentHandler, deptHandler, wfHandler, aiHandler, signatureHandler)

	// Graceful shutdown
	go func() {
		// Log all registered routes for debugging
		// for _, r := range e.Routes() {
		// 	sugar.Infof("Route Registered: %s \n %s", r.Method, r.Path)
		// }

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
