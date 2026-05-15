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
	minioClient       *minio.Client
	minioOnce         sync.Once
	minioPublicClient *minio.Client
	minioPublicOnce   sync.Once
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

// GetMinPublicClient returns a MinIO client configured with the PUBLIC endpoint
// (MINIO_SERVER_URL). This client is used ONLY for generating presigned URLs — so the
// URLs (and their signatures) are valid when accessed via the public hostname.
// Returns nil if MINIO_SERVER_URL is not set, in which case callers should fall back
// to the regular client.
func GetMinPublicClient(cfg *config.Config) *minio.Client {
	minioPublicOnce.Do(func() {
		if cfg.MinioPublicURL == "" {
			return
		}

		endpoint := cfg.MinioPublicURL
		secure := false

		if strings.HasPrefix(cfg.MinioPublicURL, "http://") || strings.HasPrefix(cfg.MinioPublicURL, "https://") {
			parsedURL, err := url.Parse(cfg.MinioPublicURL)
			if err != nil {
				log.Printf("⚠️ Failed to parse MINIO_SERVER_URL: %v", err)
				return
			}
			endpoint = parsedURL.Host
			secure = parsedURL.Scheme == "https"
		}

		c, err := minio.New(endpoint, &minio.Options{
			Creds:  credentials.NewStaticV4(cfg.MinioAccessKey, cfg.MinioSecretKey, ""),
			Secure: secure,
		})
		if err != nil {
			log.Printf("⚠️ Failed to initialize MinIO public client: %v", err)
			return
		}

		minioPublicClient = c
		log.Printf("✅ MinIO public client initialized (endpoint: %s) — used for presigned URLs", endpoint)
	})

	return minioPublicClient
}
