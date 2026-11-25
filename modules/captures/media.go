package captures

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/minio/minio-go/v7"
)

// Upload limits. The web app shrinks card photos before upload, so the image
// limit sits well above a normal phone photo after resizing.
const (
	MaxImageBytes = 5 << 20
	MaxAudioBytes = 15 << 20
	// MaxAudioSeconds is what the browser recorder allows. The server cannot
	// measure duration without decoding, so the byte limit is the hard bound.
	MaxAudioSeconds = 600
)

// Media kinds.
const (
	MediaImage = "IMAGE"
	MediaAudio = "AUDIO"
)

// sniffImage identifies JPEG, PNG and WebP by content, not by file name or declared type.
func sniffImage(b []byte) string {
	switch {
	case len(b) >= 3 && b[0] == 0xFF && b[1] == 0xD8 && b[2] == 0xFF:
		return "image/jpeg"
	case bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")):
		return "image/png"
	case len(b) >= 12 && string(b[0:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return "image/webp"
	}
	return ""
}

// sniffAudio identifies the containers browsers record or phones save: WebM/Opus
// (Chrome, Firefox), MP4/AAC (Safari), Ogg, WAV, MP3 and FLAC.
func sniffAudio(b []byte) string {
	switch {
	case len(b) >= 4 && b[0] == 0x1A && b[1] == 0x45 && b[2] == 0xDF && b[3] == 0xA3:
		return "audio/webm"
	case len(b) >= 12 && string(b[4:8]) == "ftyp":
		return "audio/mp4"
	case bytes.HasPrefix(b, []byte("OggS")):
		return "audio/ogg"
	case len(b) >= 12 && string(b[0:4]) == "RIFF" && string(b[8:12]) == "WAVE":
		return "audio/wav"
	case bytes.HasPrefix(b, []byte("fLaC")):
		return "audio/flac"
	case bytes.HasPrefix(b, []byte("ID3")), len(b) >= 2 && b[0] == 0xFF && b[1]&0xE0 == 0xE0:
		return "audio/mpeg"
	}
	return ""
}

// declaredBase returns a declared Content-Type without parameters, lower-cased.
func declaredBase(s string) string {
	if i := strings.Index(s, ";"); i >= 0 {
		s = s[:i]
	}
	return strings.ToLower(strings.TrimSpace(s))
}

// ValidateMedia checks size and content for a method and returns the kind and the sniffed MIME type.
// The declared type is only used to reject obvious mismatches.
func ValidateMedia(method, declared string, data []byte) (kind, mime string, err error) {
	if len(data) == 0 {
		return "", "", invalid("the file is empty")
	}
	d := declaredBase(declared)
	switch method {
	case MethodCard:
		if len(data) > MaxImageBytes {
			return "", "", invalid("the image is larger than %d MB", MaxImageBytes>>20)
		}
		if d != "" && !strings.HasPrefix(d, "image/") && d != "application/octet-stream" {
			return "", "", invalid("a card must be an image (JPEG, PNG or WebP)")
		}
		mime = sniffImage(data)
		if mime == "" {
			return "", "", invalid("a card must be a JPEG, PNG or WebP image")
		}
		return MediaImage, mime, nil
	case MethodVoice:
		if len(data) > MaxAudioBytes {
			return "", "", invalid("the recording is larger than %d MB", MaxAudioBytes>>20)
		}
		if d != "" && !strings.HasPrefix(d, "audio/") && d != "video/webm" && d != "video/mp4" && d != "application/octet-stream" {
			return "", "", invalid("a debrief must be an audio recording")
		}
		mime = sniffAudio(data)
		if mime == "" {
			return "", "", invalid("unsupported audio format (use WebM, MP4/M4A, Ogg, WAV, MP3 or FLAC)")
		}
		return MediaAudio, mime, nil
	}
	return "", "", invalid("this capture method takes no file")
}

func extFor(mime string) string {
	switch mime {
	case "image/jpeg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/webp":
		return ".webp"
	case "audio/webm":
		return ".webm"
	case "audio/mp4":
		return ".m4a"
	case "audio/ogg":
		return ".ogg"
	case "audio/wav":
		return ".wav"
	case "audio/flac":
		return ".flac"
	case "audio/mpeg":
		return ".mp3"
	}
	return ".bin"
}

// BlobStore keeps capture files (card photos, voice recordings). Exists lets the
// service verify a deletion instead of trusting that Delete returned nil.
type BlobStore interface {
	Put(ctx context.Context, key, mime string, data []byte) error
	Get(ctx context.Context, key string) ([]byte, error)
	Delete(ctx context.Context, key string) error
	Exists(ctx context.Context, key string) (bool, error)
}

// BlobInfo describes a stored file.
type BlobInfo struct {
	Key      string
	Modified time.Time
}

// BlobLister is implemented by stores that can list their files, which the
// orphan sweep needs.
type BlobLister interface {
	List(ctx context.Context, prefix string) ([]BlobInfo, error)
}

// ErrBlobMissing is returned by Get when the object does not exist.
var ErrBlobMissing = errors.New("file not found")

// ---- MinIO ----

// MinioStore keeps blobs in a private MinIO bucket. Objects are never served
// directly: the capture endpoints read them and stream them to authorised users.
type MinioStore struct {
	Client *minio.Client
	Bucket string
	mu     sync.Mutex
	ready  bool
}

func (m *MinioStore) ensure(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ready {
		return nil
	}
	ok, err := m.Client.BucketExists(ctx, m.Bucket)
	if err != nil {
		return err
	}
	if !ok {
		if err := m.Client.MakeBucket(ctx, m.Bucket, minio.MakeBucketOptions{}); err != nil {
			return err
		}
	}
	m.ready = true
	return nil
}

func (m *MinioStore) Put(ctx context.Context, key, mime string, data []byte) error {
	if err := m.ensure(ctx); err != nil {
		return err
	}
	_, err := m.Client.PutObject(ctx, m.Bucket, key, bytes.NewReader(data), int64(len(data)), minio.PutObjectOptions{ContentType: mime})
	return err
}

func (m *MinioStore) Get(ctx context.Context, key string) ([]byte, error) {
	obj, err := m.Client.GetObject(ctx, m.Bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, err
	}
	defer obj.Close()
	b, err := io.ReadAll(io.LimitReader(obj, MaxAudioBytes+1))
	if err != nil {
		if minio.ToErrorResponse(err).Code == "NoSuchKey" {
			return nil, ErrBlobMissing
		}
		return nil, err
	}
	return b, nil
}

func (m *MinioStore) Delete(ctx context.Context, key string) error {
	return m.Client.RemoveObject(ctx, m.Bucket, key, minio.RemoveObjectOptions{})
}

func (m *MinioStore) Exists(ctx context.Context, key string) (bool, error) {
	_, err := m.Client.StatObject(ctx, m.Bucket, key, minio.StatObjectOptions{})
	if err == nil {
		return true, nil
	}
	if minio.ToErrorResponse(err).Code == "NoSuchKey" {
		return false, nil
	}
	return false, err
}

func blobKey(tenant, id, mime string) string {
	return fmt.Sprintf("captures/%s/%s%s", tenant, id, extFor(mime))
}

// List returns the files under a prefix.
func (m *MinioStore) List(ctx context.Context, prefix string) ([]BlobInfo, error) {
	var out []BlobInfo
	for o := range m.Client.ListObjects(ctx, m.Bucket, minio.ListObjectsOptions{Prefix: prefix, Recursive: true}) {
		if o.Err != nil {
			return out, o.Err
		}
		out = append(out, BlobInfo{Key: o.Key, Modified: o.LastModified})
	}
	return out, nil
}
