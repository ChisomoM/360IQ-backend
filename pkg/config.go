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
	MetaDBURL       string
	TenantDBNames   []string
	TenantDBURLs    map[string]string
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

	// Load tenant DB names
	tenantDBNamesStr := getEnv("TENANT_DB_NAMES")
	if tenantDBNamesStr == "" {
		return nil, fmt.Errorf("TENANT_DB_NAMES is required")
	}
	tenantDBNames := strings.Split(tenantDBNamesStr, ",")
	for i, name := range tenantDBNames {
		tenantDBNames[i] = strings.TrimSpace(name)
	}

	// Build DB URLs
	tenantDBURLs := make(map[string]string)

	// Determine SSL mode based on environment
	sslMode := "disable"
	env := getEnv("ENV")
	if env == "production" {
		sslMode = "require"
	}

	for _, name := range tenantDBNames {
		dbNameEnv := "DB_DATABASE_" + strings.ToUpper(strings.ReplaceAll(name, "_", ""))
		dbName := getEnv(dbNameEnv)
		if dbName == "" {
			dbName = name // Use name if not specified
		}
		url := fmt.Sprintf("postgres://%s:%s@%s:%s/%s?sslmode=%s", username, password, host, port, dbName, sslMode)
		tenantDBURLs[name] = url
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
		defaultTenantID = "unilus_meta" // Fallback if not set, but better to be explicit in .env
	}

	config := &Config{
		MetaDBURL:       tenantDBURLs[tenantDBNames[0]], // Use first tenant as meta DB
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
		AIProvider:   getEnv("AI_PROVIDER"),
		AIModel:      getEnv("AI_MODEL"),
		OpenAIApiKey: getEnv("OPENAI_API_KEY"),
		GeminiApiKey: getEnv("GEMINI_API_KEY"),
		ClaudeApiKey: getEnv("CLAUDE_API_KEY"),
	}

	return config, nil
}

// Validate checks if the configuration is valid
func (c *Config) Validate() error {
	if c.MetaDBURL == "" {
		return fmt.Errorf("META_DB_URL is required")
	}
	if len(c.TenantDBNames) == 0 {
		return fmt.Errorf("TENANT_DB_NAMES is required")
	}
	for _, name := range c.TenantDBNames {
		if c.TenantDBURLs[name] == "" {
			return fmt.Errorf("DB URL for %s is required", name)
		}
	}
	return nil
}

// getEnv gets an environment variable
func getEnv(key string) string {
	return os.Getenv(key)
}
