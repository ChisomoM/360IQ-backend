package config

import (
	"fmt"
	"log"
	"os"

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
