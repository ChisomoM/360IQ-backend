package docknow

import (
	"context"
	"errors"
	"fmt"
	"io"

	"backend/services"

	"github.com/minio/minio-go/v7"
)

// DefaultMaxFileBytes caps how much of one stored file is read into memory.
// Uploads are limited to 50 MB (services.MaxFileSize); the cap leaves room.
const DefaultMaxFileBytes = 64 << 20

// ErrTooLarge is returned when a stored file is bigger than the reader's cap.
var ErrTooLarge = errors.New("document file is too large to read")

// MinioReader reads document files from MinIO. The bucket is the tenant id,
// cleaned the same way services.UploadService names buckets.
type MinioReader struct {
	Client   *minio.Client
	MaxBytes int64 // 0 means DefaultMaxFileBytes
}

// NewMinioReader returns a FileReader over the internal MinIO client (the one
// used for uploads, not the public presigning client).
func NewMinioReader(c *minio.Client) *MinioReader {
	return &MinioReader{Client: c, MaxBytes: DefaultMaxFileBytes}
}

var _ FileReader = (*MinioReader)(nil)

// Read implements FileReader.
func (m *MinioReader) Read(ctx context.Context, tenantID, filePath string) ([]byte, error) {
	if m == nil || m.Client == nil {
		return nil, errors.New("docknow: storage client not initialised")
	}
	bucket, err := services.SanitizeBucketName(tenantID)
	if err != nil {
		return nil, fmt.Errorf("docknow: %w", err)
	}
	obj, err := m.Client.GetObject(ctx, bucket, filePath, minio.GetObjectOptions{})
	if err != nil {
		return nil, fmt.Errorf("docknow: fetch file: %w", err)
	}
	defer obj.Close()
	limit := m.MaxBytes
	if limit <= 0 {
		limit = DefaultMaxFileBytes
	}
	data, err := io.ReadAll(io.LimitReader(obj, limit+1))
	if err != nil {
		return nil, fmt.Errorf("docknow: read file: %w", err)
	}
	if int64(len(data)) > limit {
		return nil, ErrTooLarge
	}
	return data, nil
}
