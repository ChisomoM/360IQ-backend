package config

import (
	"fmt"
	"log"
	"os"
	"strconv"

	"github.com/joho/godotenv"
)

// Config holds all configuration for the application
type Config struct {
	Port            string
	Env             string
	DefaultTenantID string

	// Database Connection Details (for creating new tenants)
	DBHost     string
	DBPort     string
	DBUsername string // legacy single-role; used as fallback when per-role creds are absent
	DBPassword string

	// Two-role DB credentials (Task 2.3 — Phase 2 prerequisite).
	// DBAppUsername connects as dims_app_user (no BYPASSRLS) for all runtime queries.
	// DBMigrationUsername connects as dims_migration_user (BYPASSRLS) for migrations and seeds.
	// Both fall back to DBUsername/DBPassword when unset so existing dev envs work unchanged.
	DBAppUsername       string
	DBAppPassword       string
	DBMigrationUsername string
	DBMigrationPassword string

	// Database Connection Pool tuning. Defaults (25/5) suit a small/medium
	// app server fronting a single Postgres instance. PostgreSQL default
	// max_connections is 100; sizing MaxOpen well below that protects the
	// database from being saturated by a single app process.
	DBPoolMaxOpen int
	DBPoolMaxIdle int

	// DBStatementTimeoutMs is appended to the DSN as PostgreSQL's
	// statement_timeout. Defaults to 30000ms.
	DBStatementTimeoutMs int

	// MinIO Configuration
	MinioURL       string
	MinioBucket    string
	MinioAccessKey string
	MinioSecretKey string
	MinioPublicURL string // public-facing URL for presigned URL rewriting (MINIO_SERVER_URL)

	// SMTP Configuration
	SMTPHost      string
	SMTPPort      string
	SMTPUsername  string
	SMTPPassword  string
	SMTPFromEmail string

	// JWT Configuration
	JWTSecret string

	// AI Configuration (Block 3 — Document Intelligence)
	AIProvider   string // "openai" | "gemini" | "claude"
	AIModel      string // e.g. "gpt-4o-mini", "gemini-2.0-flash", "claude-sonnet-4-5"
	OpenAIApiKey string
	GeminiApiKey string
	ClaudeApiKey string

	// Google OAuth Configuration (for Google Calendar integration)
	GoogleClientID         string
	GoogleClientSecret     string
	GoogleOAuthCallbackURL string

	// AvecAdmin Configuration
	AvecAdminPassword string // Optional: override default AvecAdmin password
}

// Load reads configuration from environment variables
func Load() (*Config, error) {
	// Load .env file if it exists (for local dev)
	if err := godotenv.Load(); err != nil {
		log.Println("No .env file found, using system environment variables")
	}

	host := getEnv("DB_HOST")
	if host == "" {
		return nil, fmt.Errorf("DB_HOST is required")
	}
	port := getEnv("DB_PORT")
	if port == "" {
		return nil, fmt.Errorf("DB_PORT is required")
	}
	username := getEnv("DB_USERNAME")
	if username == "" {
		return nil, fmt.Errorf("DB_USERNAME is required")
	}
	password := getEnv("DB_PASSWORD") // Allow empty for local dev

	appPort := getEnv("APP_PORT")
	if appPort == "" {
		return nil, fmt.Errorf("APP_PORT is required")
	}

	env := getEnv("ENV")
	if env == "" {
		return nil, fmt.Errorf("ENV is required")
	}

	// Default Tenant for Seeding (e.g., "dims" or tenant ID)
	defaultTenantID := getEnv("DEFAULT_TENANT_ID")
	if defaultTenantID == "" {
		defaultTenantID = "dims" // Default to "dims" tenant
	}

	config := &Config{
		Port:            appPort,
		Env:             env,
		DefaultTenantID: defaultTenantID,

		// Database Details
		DBHost:     host,
		DBPort:     port,
		DBUsername: username,
		DBPassword: password,

		// Two-role credentials (empty → fallback to DBUsername/DBPassword in db package)
		DBAppUsername:       getEnv("DB_APP_USERNAME"),
		DBAppPassword:       getEnv("DB_APP_PASSWORD"),
		DBMigrationUsername: getEnv("DB_MIGRATION_USERNAME"),
		DBMigrationPassword: getEnv("DB_MIGRATION_PASSWORD"),

		DBPoolMaxOpen:        getEnvInt("DB_POOL_MAX_OPEN", 25),
		DBPoolMaxIdle:        getEnvInt("DB_POOL_MAX_IDLE", 5),
		DBStatementTimeoutMs: getEnvInt("DB_STATEMENT_TIMEOUT_MS", 30000),

		// MinIO
		MinioURL:       getEnv("MINIO_URL"),
		MinioBucket:    getEnv("MINIO_BUCKET"),
		MinioAccessKey: getEnv("MINIO_ACCESS_KEY"), // or key
		MinioSecretKey: getEnv("MINIO_SECRET_KEY"), // or secret
		MinioPublicURL: getEnv("MINIO_SERVER_URL"),  // public URL for presigned URL rewriting

		// SMTP
		SMTPHost:      getEnv("SMTP_HOST"),
		SMTPPort:      getEnv("SMTP_PORT"),
		SMTPUsername:  getEnv("SMTP_USERNAME"),
		SMTPPassword:  getEnv("SMTP_PASSWORD"),
		SMTPFromEmail: getEnv("SMTP_FROM_EMAIL"),

		// JWT
		JWTSecret: getEnv("JWT_SECRET"),

		// AI
		AIProvider:   getEnv("AI_PROVIDER"),
		AIModel:      getEnv("AI_MODEL"),
		OpenAIApiKey: getEnv("OPENAI_API_KEY"),
		GeminiApiKey: getEnv("GEMINI_API_KEY"),
		ClaudeApiKey: getEnv("CLAUDE_API_KEY"),

		// Google OAuth
		GoogleClientID:         getEnv("GOOGLE_CLIENT_ID"),
		GoogleClientSecret:     getEnv("GOOGLE_CLIENT_SECRET"),
		GoogleOAuthCallbackURL: getEnv("GOOGLE_OAUTH_CALLBACK_URL"),

		AvecAdminPassword: getEnv("SUPER_ADMIN_PASSWORD"),
	}

	return config, nil
}

// Validate checks if the configuration is valid
func (c *Config) Validate() error {
	// Basic validation - most required fields are checked during Load()
	// Additional validation can be added here as needed
	if c.DBHost == "" || c.DBPort == "" || c.DBUsername == "" {
		return fmt.Errorf("database configuration is invalid")
	}
	return nil
}

// getEnv gets an environment variable
func getEnv(key string) string {
	return os.Getenv(key)
}

// getEnvInt reads an integer env var, falling back to the default if the
// variable is unset or unparseable. Negative values fall back to the default.
func getEnvInt(key string, defaultVal int) int {
	raw := os.Getenv(key)
	if raw == "" {
		return defaultVal
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < 0 {
		return defaultVal
	}
	return v
}
