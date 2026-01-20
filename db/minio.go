package db

import (
	config "backend/pkg"
	// "context"
	"log"
	"net/url"
	"strings"
	"sync"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

var (
	minioClient *minio.Client
	minioOnce   sync.Once
)

// GetMinClient initializes (if needed) and returns the MinIO client
func GetMinClient(cfg *config.Config) *minio.Client {
	minioOnce.Do(func() {
		if cfg.MinioURL == "" {
			log.Println("⚠️ MINIO_URL is not set. File uploads will fail.")
			return
		}

		// Parse URL to extract endpoint (host:port)
		endpoint := cfg.MinioURL
		secure := false

		// If it's a full URL, parse it
		if strings.HasPrefix(cfg.MinioURL, "http://") || strings.HasPrefix(cfg.MinioURL, "https://") {
			parsedURL, err := url.Parse(cfg.MinioURL)
			if err != nil {
				log.Fatalf("Failed to parse MINIO_URL: %v", err)
			}
			endpoint = parsedURL.Host
			secure = parsedURL.Scheme == "https"
		}

		c, err := minio.New(endpoint, &minio.Options{
			Creds:  credentials.NewStaticV4(cfg.MinioAccessKey, cfg.MinioSecretKey, ""),
			Secure: secure,
		})
		if err != nil {
			log.Fatalf("Failed to initialize MinIO client: %v", err)
		}

		minioClient = c
		log.Printf("✅ MinIO client initialized successfully (endpoint: %s)", endpoint)

		// Note: Tenant-specific buckets are created automatically on-demand during uploads
	})

	return minioClient
}
