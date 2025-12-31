package main

import (
	"context"
	"log"
	"os"
	"os/signal"
	"syscall"
	"time"

	"backend/internal/db"
	internalMiddleware "backend/internal/middleware"
	config "backend/pkg"

	// "backend/pkg/config"

	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"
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

	// Run migrations
	if err := db.RunMigrations(sugar); err != nil {
		sugar.Fatalf("Failed to run migrations: %v", err)
	}

	// Run seeding (Only in development)
	if cfg.Env == "development" {
		if err := db.Seed(cfg, sugar); err != nil {
			sugar.Warnf("Failed to run seeding: %v", err)
		}
	}

	// Initialize Echo server
	e := echo.New()
	e.HideBanner = true
	// e.Logger = echo.WrapLogger(logger) // Not available in v4, and we use Zap middleware anyway

	// Middleware
	e.Use(internalMiddleware.LoggerWithZap(logger))
	allowedOrigins := []string{"*"} // Default for local dev
	if cfg.Env == "production" {
		// TODO: Replace with actual production domains
		allowedOrigins = []string{"https://zute.unionnexus.zm"}
	}

	e.Use(middleware.CORSWithConfig(middleware.CORSConfig{
		AllowOrigins: allowedOrigins,
		AllowMethods: []string{echo.GET, echo.POST, echo.PUT, echo.DELETE, echo.OPTIONS, echo.PATCH},
	}))
	e.Use(internalMiddleware.TenantMiddleware(sugar))

	// Routes
	e.GET("/api/v1/health", func(c echo.Context) error {
		tenantID := c.Get("tenantID").(string)
		return c.JSON(200, map[string]interface{}{
			"status":    "ok",
			"service":   "Union Nexus Backend",
			"tenant":    tenantID,
			"timestamp": time.Now().UTC(),
		})
	})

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
