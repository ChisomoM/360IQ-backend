package config

import (
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"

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
	DBName     string
	DBUsername string // legacy single-role; used as fallback when per-role creds are absent
	DBPassword string

	// Two-role DB credentials (Task 2.3 — Phase 2 prerequisite).
	// DBAppUsername connects as the app role (no BYPASSRLS) for all runtime queries.
	// DBMigrationUsername connects as the migration role (BYPASSRLS) for migrations and seeds.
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
	MinioMetaBucket string // bucket for tenant-level assets such as logos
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
	OpenAIApiKey string
	ClaudeApiKey string

	// Claude provider port (internal/llm). Model roles fall back to
	// llm.DefaultRoles when empty.
	ClaudeBaseURL     string // optional, for a proxy or tests
	AIModelLoop       string
	AIModelExtract    string
	AIModelClassify   string
	ClaudeMaxRetries  string // integer; empty means 2
	ClaudeTimeoutSecs string // integer; empty means 90

	// Speech-to-text (internal/stt), self-hosted Whisper on CPU. Empty base URL disables voice.
	WhisperBaseURL string
	WhisperModel   string
	WhisperAPIKey  string

	// Google OAuth Configuration (for Google Calendar integration)
	GoogleClientID         string
	GoogleClientSecret     string
	GoogleOAuthCallbackURL string

	// IQ360Admin (ControlHub) Configuration
	IQ360AdminEmail    string
	IQ360AdminPassword string

	// Default tenant super admin created by the RBAC seed
	SeedAdminEmail    string
	SeedAdminPassword string

	// FrontendURL is the base URL of the web app (used for post-OAuth redirects).
	FrontendURL string

	// CORSAllowedOrigins is the list of origins allowed to call the API.
	CORSAllowedOrigins []string

	// External signing (modules/esign). The seal key signs the hash of every
	// sealed PDF; sending is refused without it. Old keys ("id:key,id:key")
	// keep verifying seals made before a rotation.
	ESignSealKey       string
	ESignSealKeyID     string
	ESignSealOldKeys   string
	ESignRetentionDays string // completed envelopes, signer personal data; default 2555
	ESignRetentionOpen string // declined, expired, cancelled; default 365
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
	dbName := getEnv("DB_NAME")
	if dbName == "" {
		return nil, fmt.Errorf("DB_NAME is required")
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

	// Default Tenant for Seeding. Optional: when empty, tenant seeding is skipped
	// and tenants are created via the ControlHub dashboard.
	defaultTenantID := getEnv("DEFAULT_TENANT_ID")

	metaBucket := getEnv("MINIO_META_BUCKET")
	if metaBucket == "" {
		return nil, fmt.Errorf("MINIO_META_BUCKET is required")
	}

	superAdminEmail := getEnv("SUPER_ADMIN_EMAIL")
	superAdminPassword := getEnv("SUPER_ADMIN_PASSWORD")
	if superAdminEmail == "" || superAdminPassword == "" {
		return nil, fmt.Errorf("SUPER_ADMIN_EMAIL and SUPER_ADMIN_PASSWORD are required")
	}

	seedAdminEmail := getEnv("SEED_ADMIN_EMAIL")
	seedAdminPassword := getEnv("SEED_ADMIN_PASSWORD")
	if seedAdminEmail == "" || seedAdminPassword == "" {
		return nil, fmt.Errorf("SEED_ADMIN_EMAIL and SEED_ADMIN_PASSWORD are required")
	}

	frontendURL := strings.TrimRight(getEnv("FRONTEND_URL"), "/")
	if frontendURL == "" {
		return nil, fmt.Errorf("FRONTEND_URL is required")
	}

	// CORS origins: comma-separated; defaults to just the frontend URL.
	corsOrigins := splitCSV(getEnv("CORS_ALLOWED_ORIGINS"))
	if len(corsOrigins) == 0 {
		corsOrigins = []string{frontendURL}
	}

	config := &Config{
		Port:            appPort,
		Env:             env,
		DefaultTenantID: defaultTenantID,

		// Database Details
		DBHost:     host,
		DBPort:     port,
		DBName:     dbName,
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
		MinioMetaBucket: metaBucket,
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
		OpenAIApiKey: getEnv("OPENAI_API_KEY"),
		ClaudeApiKey: getEnv("CLAUDE_API_KEY"),

		ClaudeBaseURL:     getEnv("CLAUDE_BASE_URL"),
		AIModelLoop:       getEnv("AI_MODEL_LOOP"),
		AIModelExtract:    getEnv("AI_MODEL_EXTRACT"),
		AIModelClassify:   getEnv("AI_MODEL_CLASSIFY"),
		ClaudeMaxRetries:  getEnv("CLAUDE_MAX_RETRIES"),
		ClaudeTimeoutSecs: getEnv("CLAUDE_TIMEOUT_SECONDS"),

		WhisperBaseURL: getEnv("WHISPER_BASE_URL"),
		WhisperModel:   getEnv("WHISPER_MODEL"),
		WhisperAPIKey:  getEnv("WHISPER_API_KEY"),

		// Google OAuth
		GoogleClientID:         getEnv("GOOGLE_CLIENT_ID"),
		GoogleClientSecret:     getEnv("GOOGLE_CLIENT_SECRET"),
		GoogleOAuthCallbackURL: getEnv("GOOGLE_OAUTH_CALLBACK_URL"),

		IQ360AdminEmail:    superAdminEmail,
		IQ360AdminPassword: superAdminPassword,

		SeedAdminEmail:    seedAdminEmail,
		SeedAdminPassword: seedAdminPassword,

		FrontendURL:        frontendURL,
		CORSAllowedOrigins: corsOrigins,

		ESignSealKey:       os.Getenv("ESIGN_SEAL_KEY"),
		ESignSealKeyID:     os.Getenv("ESIGN_SEAL_KEY_ID"),
		ESignSealOldKeys:   os.Getenv("ESIGN_SEAL_OLD_KEYS"),
		ESignRetentionDays: os.Getenv("ESIGN_RETENTION_DAYS"),
		ESignRetentionOpen: os.Getenv("ESIGN_RETENTION_OPEN_DAYS"),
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

// splitCSV splits a comma-separated string, trimming spaces and dropping empty items.
func splitCSV(raw string) []string {
	var out []string
	for _, part := range strings.Split(raw, ",") {
		if p := strings.TrimSpace(part); p != "" {
			out = append(out, p)
		}
	}
	return out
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
