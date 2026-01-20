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

// Manager manages database connections for meta and tenant DBs
type Manager struct {
	metaDB    *gorm.DB
	tenantDBs map[string]*gorm.DB
	mu        sync.RWMutex
}

var instance *Manager
var once sync.Once

// Initialize sets up database connections
func Initialize(cfg *config.Config, logger *zap.SugaredLogger) error {
	var err error
	once.Do(func() {
		instance = &Manager{
			tenantDBs: make(map[string]*gorm.DB),
		}

		// Connect to meta DB
		instance.metaDB, err = connectDB(cfg.MetaDBURL, logger)
		if err != nil {
			err = fmt.Errorf("failed to connect to meta DB: %w", err)
			return
		}
		logger.Info("Connected to meta database")

		// Connect to tenant DBs
		for _, name := range cfg.TenantDBNames {
			if name == "meta" {
				continue // Already connected
			}
			dbURL, exists := cfg.TenantDBURLs[name]
			if !exists {
				err = fmt.Errorf("DB URL for %s not found", name)
				return
			}
			db, connErr := connectDB(dbURL, logger)
			if connErr != nil {
				err = fmt.Errorf("failed to connect to tenant DB %s: %w", name, connErr)
				return
			}
			instance.tenantDBs[name] = db
			logger.Infof("Connected to tenant database: %s", name)
		}
	})
	return err
}

// GetMetaDB returns the meta database connection
func GetMetaDB() *gorm.DB {
	instance.mu.RLock()
	defer instance.mu.RUnlock()
	return instance.metaDB
}

// GetTenantDB returns the tenant database connection
func GetTenantDB(tenantID string) *gorm.DB {
	instance.mu.RLock()
	defer instance.mu.RUnlock()
	return instance.tenantDBs[tenantID]
}

// RegisterTenantDB dynamically adds a new tenant database connection
func RegisterTenantDB(name string, dsn string, logger *zap.SugaredLogger) error {
	db, err := connectDB(dsn, logger)
	if err != nil {
		return err
	}

	instance.mu.Lock()
	defer instance.mu.Unlock()
	instance.tenantDBs[name] = db
	return nil
}

// Close closes all database connections
func Close() error {
	instance.mu.Lock()
	defer instance.mu.Unlock()

	if instance.metaDB != nil {
		sqlDB, _ := instance.metaDB.DB()
		if err := sqlDB.Close(); err != nil {
			return err
		}
	}

	for _, db := range instance.tenantDBs {
		sqlDB, _ := db.DB()
		if err := sqlDB.Close(); err != nil {
			return err
		}
	}
	return nil
}

// connectDB establishes a connection to a PostgreSQL database
func connectDB(dsn string, logger *zap.SugaredLogger) (*gorm.DB, error) {
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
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
