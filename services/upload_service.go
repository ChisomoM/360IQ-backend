package services

import (
	config "backend/pkg"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"mime/multipart"
	"net/url"
	"path/filepath"
	"regexp"

	"strings"
	"time"

	"github.com/disintegration/imaging"
	"github.com/google/uuid"
	"github.com/minio/minio-go/v7"
)

const (
	MaxFileSize = 50 << 20 // 50MB
)

var (
	AllowedExtensions = []string{".jpg", ".jpeg", ".png", ".pdf", ".docx", ".doc", ".xlsx", ".xls", ".csv", ".pptx", ".txt"}
)

type UploadService struct {
	minioClient       *minio.Client // internal — used for all operations (upload, bucket, get)
	minioPublicClient *minio.Client // public — used ONLY for presigned URL generation
	cfg               *config.Config
}

func NewUploadService(minioClient *minio.Client, minioPublicClient *minio.Client, cfg *config.Config) *UploadService {
	return &UploadService{
		minioClient:       minioClient,
		minioPublicClient: minioPublicClient,
		cfg:               cfg,
	}
}

// SanitizeBucketName is the bucket name used for a tenant's files; other
// packages that read stored files use it so the names always match.
func SanitizeBucketName(bucket string) (string, error) { return sanitizeBucketName(bucket) }

// HashFile returns the SHA-256 (hex) of an uploaded file and rewinds it.
func HashFile(file io.ReadSeeker) (string, error) {
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", fmt.Errorf("rewind file: %w", err)
	}
	h := sha256.New()
	if _, err := io.Copy(h, file); err != nil {
		return "", fmt.Errorf("hash file: %w", err)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return "", fmt.Errorf("rewind file: %w", err)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// sanitizeBucketName makes a best-effort to produce a DNS-compliant S3/MinIO bucket name.
// It lowercases, replaces underscores with dashes, strips invalid characters and
// trims leading/trailing dots or dashes. Returns an error if the resulting name
// is still invalid (length or IP-like).
func sanitizeBucketName(bucket string) (string, error) {
	b := strings.TrimSpace(bucket)
	b = strings.ToLower(b)
	b = strings.ReplaceAll(b, "_", "-")

	// allow only a-z, 0-9, dot and dash
	re := regexp.MustCompile(`[^a-z0-9\.-]`)
	b = re.ReplaceAllString(b, "")

	// trim leading/trailing dots or dashes
	b = strings.Trim(b, ".-")

	if len(b) < 3 || len(b) > 63 {
		return "", fmt.Errorf("bucket name %q invalid length", b)
	}

	// disallow bucket names that look like IPv4 addresses
	ipRe := regexp.MustCompile(`^\d+\.\d+\.\d+\.\d+$`)
	if ipRe.MatchString(b) {
		return "", fmt.Errorf("bucket name %q cannot be an IP address", b)
	}

	return b, nil
}

// UploadFile uploads a file to MinIO and returns the relative path/filename
func (s *UploadService) UploadFile(file multipart.File, header *multipart.FileHeader, bucket, folder string) (string, error) {
	if s.minioClient == nil {
		return "", fmt.Errorf("MinIO client is not initialized")
	}

	// Validate file
	if err := s.ValidateFile(header); err != nil {
		return "", err
	}

	bucketName, err := sanitizeBucketName(bucket)
	if err != nil {
		return "", fmt.Errorf("invalid bucket name: %w", err)
	}

	// Ensure bucket exists
	exists, err := s.minioClient.BucketExists(context.Background(), bucketName)
	if err != nil {
		return "", fmt.Errorf("failed to check bucket existence: %w", err)
	}
	if !exists {
		err = s.minioClient.MakeBucket(context.Background(), bucketName, minio.MakeBucketOptions{})
		if err != nil {
			return "", fmt.Errorf("failed to create bucket: %w", err)
		}
	}

	// Generate unique filename
	ext := filepath.Ext(header.Filename)
	filename := fmt.Sprintf("%s/%s%s", folder, uuid.New().String(), ext) // e.g., "applications/abc-123.jpg"

	// Upload to MinIO
	_, err = s.minioClient.PutObject(
		context.Background(),
		bucketName,
		filename,
		file,
		header.Size,
		minio.PutObjectOptions{
			ContentType: header.Header.Get("Content-Type"),
		},
	)
	if err != nil {
		return "", fmt.Errorf("failed to upload file: %w", err)
	}

	// Generate thumbnail for images
	if ext == ".jpg" || ext == ".jpeg" || ext == ".png" {
		go s.CreateThumbnail(file, filename, header.Header.Get("Content-Type"))
	}

	return filename, nil
}

// GetFile retrieves a file from MinIO
func (s *UploadService) GetFile(bucket, filename string) (*minio.Object, error) {
	if s.minioClient == nil {
		return nil, fmt.Errorf("MinIO client is not initialized")
	}

	bucketName, err := sanitizeBucketName(bucket)
	if err != nil {
		return nil, fmt.Errorf("invalid bucket name: %w", err)
	}

	return s.minioClient.GetObject(
		context.Background(),
		bucketName,
		filename,
		minio.GetObjectOptions{},
	)
}

// GetFileURL returns the full URL for a file (if MinIO is public or using presigned URLs)
// For now, we return a path that our backend proxy can serve
func (s *UploadService) GetFileURL(bucket, filename string) string {
	if filename == "" {
		return ""
	}

	if s.minioClient == nil {
		fmt.Printf("⚠️ MinIO client is nil when trying to get URL for %s/%s\n", bucket, filename)
		return ""
	}

	bucketName, err := sanitizeBucketName(bucket)
	if err != nil {
		fmt.Printf("⚠️ invalid bucket name when generating presigned URL: %v\n", err)
		return ""
	}

	// Use the public client (initialized with MINIO_SERVER_URL) for presigning so the
	// generated URL's host AND signature match what the browser will request.
	// Fall back to internal client if no public client configured.
	signingClient := s.minioPublicClient
	if signingClient == nil {
		signingClient = s.minioClient
	}

	reqParams := make(url.Values)
	presignedURL, err := signingClient.PresignedGetObject(
		context.Background(),
		bucketName,
		filename,
		time.Hour*24, // URL valid for 24 hours
		reqParams,
	)
	if err != nil {
		fmt.Printf("⚠️ Failed to generate presigned URL for bucket=%s, file=%s: %v\n", bucketName, filename, err)
		return ""
	}

	return presignedURL.String()
}

// FreshURL generates a new presigned URL from either a stored object path or a legacy full URL.
// Legacy records stored the full presigned URL (including internal hostname); this extracts the
// object key so a fresh URL with the correct public hostname can be generated.
func (s *UploadService) FreshURL(bucket, stored string) string {
	if stored == "" {
		return ""
	}
	key := stored
	if strings.HasPrefix(stored, "http") {
		parsed, err := url.Parse(stored)
		if err != nil {
			return ""
		}
		bucketName, err := sanitizeBucketName(bucket)
		if err != nil {
			return ""
		}
		prefix := "/" + bucketName + "/"
		if strings.HasPrefix(parsed.Path, prefix) {
			key = parsed.Path[len(prefix):]
		} else {
			return ""
		}
	}
	return s.GetFileURL(bucket, key)
}

// ValidateFile checks file size and extension
func (s *UploadService) ValidateFile(header *multipart.FileHeader) error {
	// Check size
	if header.Size > MaxFileSize {
		return fmt.Errorf("file size exceeds limit of %d bytes", MaxFileSize)
	}

	// Check extension
	ext := strings.ToLower(filepath.Ext(header.Filename))
	allowed := false
	for _, a := range AllowedExtensions {
		if ext == a {
			allowed = true
			break
		}
	}

	if !allowed {
		return fmt.Errorf("file type %s is not allowed. Allowed types: %s", ext, strings.Join(AllowedExtensions, ", "))
	}

	return nil
}

// CreateThumbnail generates a 200x200 thumbnail and uploads it
func (s *UploadService) CreateThumbnail(file multipart.File, originalFilename, contentType string) error {
	// Seek to beginning because original upload consumed the reader
	if _, err := file.Seek(0, 0); err != nil {
		return err
	}

	// Decode image
	img, err := imaging.Decode(file)
	if err != nil {
		return err
	}

	// Resize to 200x200
	thumb := imaging.Thumbnail(img, 200, 200, imaging.Lanczos)

	// Encode to buffer
	var buf bytes.Buffer
	ext := filepath.Ext(originalFilename)
	var format imaging.Format
	switch strings.ToLower(ext) {
	case ".jpg", ".jpeg":
		format = imaging.JPEG
	case ".png":
		format = imaging.PNG
	default:
		return fmt.Errorf("unsupported format for thumbnail")
	}

	if err := imaging.Encode(&buf, thumb, format); err != nil {
		return err
	}

	// Upload thumbnail
	thumbFilename := strings.Replace(originalFilename, ext, "_thumb"+ext, 1)
	thumbBucket, err := sanitizeBucketName(s.cfg.MinioBucket)
	if err != nil {
		return err
	}

	_, err = s.minioClient.PutObject(
		context.Background(),
		thumbBucket,
		thumbFilename,
		&buf,
		int64(buf.Len()),
		minio.PutObjectOptions{
			ContentType: contentType,
		},
	)

	return err
}
