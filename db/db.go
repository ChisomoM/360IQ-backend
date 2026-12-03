package db

import (
	"fmt"
	"net/url"
	"sync"
	"time"

	config "backend/pkg"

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

// Initialize sets up the application database connection using the app role credentials.
// The app role has no BYPASSRLS so RLS policies are enforced on every query it issues.
func Initialize(cfg *config.Config, logger *zap.SugaredLogger) error {
	var err error
	once.Do(func() {
		instance = &Manager{}

		username, password := resolveAppCreds(cfg)
		dsn := buildDSN(cfg, cfg.DBName, username, password)
		instance.db, err = connectDB(dsn, cfg, logger)
		if err != nil {
			err = fmt.Errorf("failed to connect to database: %w", err)
			return
		}
		logger.Infow("Connected to database (app user)",
			"user", username,
			"max_open", cfg.DBPoolMaxOpen,
			"max_idle", cfg.DBPoolMaxIdle,
			"statement_timeout_ms", cfg.DBStatementTimeoutMs,
		)
	})
	return err
}

// ConnectMigrationDB returns a one-shot connection as the migration role (BYPASSRLS).
// Used exclusively for RunMigrations and Seed at startup; caller must close the returned *gorm.DB.
func ConnectMigrationDB(cfg *config.Config, logger *zap.SugaredLogger) (*gorm.DB, error) {
	username, password := resolveMigrationCreds(cfg)
	dsn := buildDSN(cfg, cfg.DBName, username, password)
	db, err := connectDB(dsn, cfg, logger)
	if err != nil {
		return nil, fmt.Errorf("failed to connect as migration user: %w", err)
	}
	logger.Infow("Connected to database (migration user)", "user", username)
	return db, nil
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

// buildDSN builds a PostgreSQL DSN for a given database name and explicit credentials.
// Appends statement_timeout (milliseconds) so any query that runs longer than
// the configured budget is cancelled by Postgres rather than tying up a pool slot.
func buildDSN(cfg *config.Config, dbName, username, password string) string {
	sslMode := "disable"
	if cfg.Env == "production" {
		sslMode = "require"
	}
	stmtTimeout := cfg.DBStatementTimeoutMs
	if stmtTimeout <= 0 {
		stmtTimeout = 30000
	}
	// url.URL escapes the credentials, so a password with @, :, / or # in it
	// does not change which host or database the address names.
	dsn := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(username, password),
		Host:     cfg.DBHost + ":" + cfg.DBPort,
		Path:     "/" + dbName,
		RawQuery: fmt.Sprintf("sslmode=%s&statement_timeout=%d", sslMode, stmtTimeout),
	}
	return dsn.String()
}

// resolveAppCreds returns the runtime DB credentials (app role), falling back
// to the legacy single-role credentials when the per-role vars are absent.
func resolveAppCreds(cfg *config.Config) (username, password string) {
	username = cfg.DBAppUsername
	if username == "" {
		username = cfg.DBUsername
	}
	password = cfg.DBAppPassword
	if password == "" {
		password = cfg.DBPassword
	}
	return
}

// resolveMigrationCreds returns the migration DB credentials (migration role),
// falling back to the legacy single-role credentials when unset.
func resolveMigrationCreds(cfg *config.Config) (username, password string) {
	username = cfg.DBMigrationUsername
	if username == "" {
		username = cfg.DBUsername
	}
	password = cfg.DBMigrationPassword
	if password == "" {
		password = cfg.DBPassword
	}
	return
}

// connectDB establishes a connection to a PostgreSQL database
func connectDB(dsn string, cfg *config.Config, logger *zap.SugaredLogger) (*gorm.DB, error) {
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
		DisableForeignKeyConstraintWhenMigrating: true,
	})
	if err != nil {
		return nil, err
	}
	if err := RegisterTenantCallbacks(db); err != nil {
		return nil, err
	}

	sqlDB, err := db.DB()
	if err != nil {
		return nil, err
	}

	maxOpen := cfg.DBPoolMaxOpen
	if maxOpen <= 0 {
		maxOpen = 25
	}
	maxIdle := cfg.DBPoolMaxIdle
	if maxIdle <= 0 {
		maxIdle = 5
	}
	if maxIdle > maxOpen {
		maxIdle = maxOpen
	}

	sqlDB.SetMaxOpenConns(maxOpen)
	sqlDB.SetMaxIdleConns(maxIdle)
	// ConnMaxLifetime forces idle connections to be recycled hourly, which
	// avoids long-lived connections accumulating server-side state and gives
	// load balancers a chance to rebalance after a Postgres failover.
	sqlDB.SetConnMaxLifetime(time.Hour)

	if err := sqlDB.Ping(); err != nil {
		return nil, err
	}

	return db, nil
}
