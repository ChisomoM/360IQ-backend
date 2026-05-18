package global

import (
	config "backend/pkg"
	"backend/services"

	"go.uber.org/zap"
)

// App holds all shared infrastructure for the application.
// This is the only place where top-level infrastructure services (email, upload, config, logger)
// are initialized and stored. It is passed to module factories at startup.
//
// CRITICAL RULE: App NEVER contains *gorm.DB (or any tenant-scoped resource).
// DB access is always per-request, scoped by TenantMiddleware, and passed through
// handler → service as a method parameter.
type App struct {
	Config *config.Config
	Logger *zap.SugaredLogger

	// Infrastructure services (tenant-agnostic)
	Email  *services.EmailService
	Upload *services.UploadService
}

// New creates a new App with all infrastructure services initialized.
// This is called once at startup in main().
func New(cfg *config.Config, logger *zap.SugaredLogger, emailService *services.EmailService, uploadService *services.UploadService) *App {
	return &App{
		Config: cfg,
		Logger: logger,
		Email:  emailService,
		Upload: uploadService,
	}
}
