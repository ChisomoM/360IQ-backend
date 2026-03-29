package config

import (
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/joho/godotenv"
)

// Config holds all configuration for the application
type Config struct {
	MetaDBName      string            // Meta database name (e.g., "dims_meta")
	MetaDBURL       string            // Meta database full URL
	TenantDBNames   []string          // Legacy: Optional list of tenant DB names for backward compat
	TenantDBURLs    map[string]string // Legacy: Optional map of tenant DB URLs
	Port            string
	Env             string
	DefaultTenantID string

	// Database Connection Details (for creating new tenants)
	DBHost     string
	DBPort     string
	DBUsername string
	DBPassword string

	// MinIO Configuration
	MinioURL       string
	MinioBucket    string
	MinioAccessKey string
	MinioSecretKey string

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

	// Determine SSL mode based on environment
	sslMode := "disable"
	env := getEnv("ENV")
	if env == "production" {
		sslMode = "require"
	}

	// Load META_DB_NAME and build meta DB URL
	metaDBName := getEnv("META_DB_NAME")
	if metaDBName == "" {
		metaDBName = "dims_meta" // Default to dims_meta
	}
	metaDBURL := fmt.Sprintf("postgres://%s:%s@%s:%s/%s?sslmode=%s", username, password, host, port, metaDBName, sslMode)

	// Load TENANT_DB_NAMES (now optional for backward compat)
	// If provided, use it; otherwise, auto-discovery from meta DB happens at db.Initialize()
	tenantDBNamesStr := getEnv("TENANT_DB_NAMES")
	var tenantDBNames []string
	var tenantDBURLs map[string]string

	if tenantDBNamesStr != "" {
		// Legacy: if provided, build URLs
		tenantDBNames = strings.Split(tenantDBNamesStr, ",")
		for i, name := range tenantDBNames {
			tenantDBNames[i] = strings.TrimSpace(name)
		}
		tenantDBURLs = make(map[string]string)
		for _, name := range tenantDBNames {
			dbNameEnv := "DB_DATABASE_" + strings.ToUpper(strings.ReplaceAll(name, "_", ""))
			dbName := getEnv(dbNameEnv)
			if dbName == "" {
				dbName = name // Use name if not specified
			}
			url := fmt.Sprintf("postgres://%s:%s@%s:%s/%s?sslmode=%s", username, password, host, port, dbName, sslMode)
			tenantDBURLs[name] = url
		}
	} else {
		// New: empty list; auto-discovery from meta DB
		tenantDBURLs = make(map[string]string)
	}

	appPort := getEnv("APP_PORT")
	if appPort == "" {
		return nil, fmt.Errorf("APP_PORT is required")
	}
	env = getEnv("ENV")
	if env == "" {
		return nil, fmt.Errorf("ENV is required")
	}

	// Default Tenant for Seeding
	defaultTenantID := getEnv("DEFAULT_TENANT_ID")
	if defaultTenantID == "" {
		defaultTenantID = metaDBName // Use meta DB name as default
	}

	config := &Config{
		MetaDBName:      metaDBName,
		MetaDBURL:       metaDBURL,
		TenantDBNames:   tenantDBNames,
		TenantDBURLs:    tenantDBURLs,
		Port:            appPort,
		Env:             env,
		DefaultTenantID: defaultTenantID,

		// Database Details
		DBHost:     host,
		DBPort:     port,
		DBUsername: username,
		DBPassword: password,

		// MinIO
		MinioURL:       getEnv("MINIO_URL"),
		MinioBucket:    getEnv("MINIO_BUCKET"),
		MinioAccessKey: getEnv("MINIO_ACCESS_KEY"), // or key
		MinioSecretKey: getEnv("MINIO_SECRET_KEY"), // or secret

		// SMTP
		SMTPHost:      getEnv("SMTP_HOST"),
		SMTPPort:      getEnv("SMTP_PORT"),
		SMTPUsername:  getEnv("SMTP_USERNAME"),
		SMTPPassword:  getEnv("SMTP_PASSWORD"),
		SMTPFromEmail: getEnv("SMTP_FROM_EMAIL"),

		// JWT
		JWTSecret: getEnv("JWT_SECRET"),

		// AI
		AIProvider:     getEnv("AI_PROVIDER"),
		AIModel:        getEnv("AI_MODEL"),
		OpenAIApiKey:   getEnv("OPENAI_API_KEY"),
		GeminiApiKey:   getEnv("GEMINI_API_KEY"),
		ClaudeApiKey:   getEnv("CLAUDE_API_KEY"),
		AvecAdminPassword: getEnv("SUPER_ADMIN_PASSWORD"),
	}

	return config, nil
}

// Validate checks if the configuration is valid
func (c *Config) Validate() error {
	if c.MetaDBURL == "" {
		return fmt.Errorf("META_DB_URL is required")
	}
	// TENANT_DB_NAMES is now optional; tenants can be auto-discovered from meta DB
	// If provided for backward compat, validate those URLs exist
	if len(c.TenantDBNames) > 0 {
		for _, name := range c.TenantDBNames {
			if c.TenantDBURLs[name] == "" {
				return fmt.Errorf("DB URL for %s is required", name)
			}
		}
	}
	return nil
}

// getEnv gets an environment variable
func getEnv(key string) string {
	return os.Getenv(key)
}
