package db

import (
	"fmt"
	"sync"

	config "backend/pkg"
	// config "backend"
	// "Backend/pkg/config"

	"go.uber.org/zap"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// Manager manages database connections for the unified tenant database
type Manager struct {
	db *gorm.DB
	mu sync.RWMutex
}

var instance *Manager
var once sync.Once

// Initialize sets up the database connection
func Initialize(cfg *config.Config, logger *zap.SugaredLogger) error {
	var err error
	once.Do(func() {
		instance = &Manager{}

		// Build DSN for the unified database using individual components
		dsn := buildDSN(cfg, "dims_main")
		instance.db, err = connectDB(dsn, logger)
		if err != nil {
			err = fmt.Errorf("failed to connect to database: %w", err)
			return
		}
		logger.Info("Connected to database")
	})
	return err
}

// GetDB returns the database connection (scoped by middleware with tenant_id)
func GetDB() *gorm.DB {
	instance.mu.RLock()
	defer instance.mu.RUnlock()
	return instance.db
}

// Close closes the database connection
func Close() error {
	instance.mu.Lock()
	defer instance.mu.Unlock()

	if instance.db != nil {
		sqlDB, _ := instance.db.DB()
		if err := sqlDB.Close(); err != nil {
			return err
		}
	}
	return nil
}

// buildDSN builds a PostgreSQL DSN for a given database name
func buildDSN(cfg *config.Config, dbName string) string {
	sslMode := "disable"
	if cfg.Env == "production" {
		sslMode = "require"
	}
	return fmt.Sprintf("postgres://%s:%s@%s:%s/%s?sslmode=%s",
		cfg.DBUsername, cfg.DBPassword, cfg.DBHost, cfg.DBPort, dbName, sslMode)
}

// connectDB establishes a connection to a PostgreSQL database
func connectDB(dsn string, logger *zap.SugaredLogger) (*gorm.DB, error) {
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
		DisableForeignKeyConstraintWhenMigrating: true,
	})
	if err != nil {
		return nil, err
	}

	// Configure connection pool
	sqlDB, err := db.DB()
	if err != nil {
		return nil, err
	}

	sqlDB.SetMaxIdleConns(10)
	sqlDB.SetMaxOpenConns(100)

	// Test connection
	if err := sqlDB.Ping(); err != nil {
		return nil, err
	}

	return db, nil
}
