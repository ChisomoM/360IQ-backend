package tenantmove

import (
	"context"
	"fmt"

	"github.com/minio/minio-go/v7"
)

// Object is one stored file.
type Object struct {
	Key  string
	Size int64
}

// ObjectStore is the part of object storage the move needs. Copy must leave
// the source object as it is.
type ObjectStore interface {
	BucketExists(ctx context.Context, bucket string) (bool, error)
	MakeBucket(ctx context.Context, bucket string) error
	List(ctx context.Context, bucket string) ([]Object, error)
	Copy(ctx context.Context, srcBucket, dstBucket, key string) error
}

// FileReport says what is in the two buckets and what was copied.
type FileReport struct {
	Skipped    bool
	OldExists  bool
	OldObjects int
	OldBytes   int64
	NewExists  bool
	NewObjects int
	NewBytes   int64
	Present    int // old objects already in the new bucket with the same size
	Foreign    int // objects in the new bucket that are not in the old one
	Copied     int
	Verified   bool
}

func listBucket(ctx context.Context, s ObjectStore, bucket string) (bool, map[string]int64, error) {
	ok, err := s.BucketExists(ctx, bucket)
	if err != nil {
		return false, nil, fmt.Errorf("check bucket %s: %w", bucket, err)
	}
	objs := map[string]int64{}
	if !ok {
		return false, objs, nil
	}
	list, err := s.List(ctx, bucket)
	if err != nil {
		return true, nil, fmt.Errorf("list bucket %s: %w", bucket, err)
	}
	for _, o := range list {
		objs[o.Key] = o.Size
	}
	return true, objs, nil
}

// inspectFiles fills rep.Files without changing anything.
func inspectFiles(ctx context.Context, s ObjectStore, rep *Report) error {
	f := FileReport{}
	var oldObjs, newObjs map[string]int64
	var err error
	if f.OldExists, oldObjs, err = listBucket(ctx, s, rep.OldBucket); err != nil {
		return err
	}
	if f.NewExists, newObjs, err = listBucket(ctx, s, rep.NewBucket); err != nil {
		return err
	}
	for _, size := range oldObjs {
		f.OldObjects++
		f.OldBytes += size
	}
	for k, size := range newObjs {
		f.NewObjects++
		f.NewBytes += size
		if osz, ok := oldObjs[k]; !ok {
			f.Foreign++
		} else if osz == size {
			f.Present++
		}
	}
	rep.Files = f
	return nil
}

// copyFiles copies every old object that is not yet in the new bucket with the
// same size, then checks that each old object is there with its size. With
// allowExtra (the database was already moved) objects added to the new bucket
// since then are expected; otherwise they mean the new id is in use.
func copyFiles(ctx context.Context, s ObjectStore, rep *Report, allowExtra bool) error {
	oldExists, oldObjs, err := listBucket(ctx, s, rep.OldBucket)
	if err != nil {
		return err
	}
	newExists, newObjs, err := listBucket(ctx, s, rep.NewBucket)
	if err != nil {
		return err
	}
	if !allowExtra {
		for k := range newObjs {
			if _, ok := oldObjs[k]; !ok {
				return fmt.Errorf("%w: the new bucket holds objects that are not in the old bucket", ErrNewInUse)
			}
		}
	}
	if !oldExists || len(oldObjs) == 0 {
		rep.Files.Verified = true
		return nil
	}
	if !newExists {
		if err := s.MakeBucket(ctx, rep.NewBucket); err != nil {
			return fmt.Errorf("create bucket %s: %w", rep.NewBucket, err)
		}
	}
	for k, size := range oldObjs {
		if nsz, ok := newObjs[k]; ok && nsz == size {
			continue
		}
		if err := s.Copy(ctx, rep.OldBucket, rep.NewBucket, k); err != nil {
			return fmt.Errorf("%w: copy failed after %d objects: %v", ErrFiles, rep.Files.Copied, err)
		}
		rep.Files.Copied++
	}
	_, after, err := listBucket(ctx, s, rep.NewBucket)
	if err != nil {
		return err
	}
	missing := 0
	for k, size := range oldObjs {
		if nsz, ok := after[k]; !ok || nsz != size {
			missing++
		}
	}
	if missing > 0 {
		return fmt.Errorf("%w: %d objects are missing or differ in size in the new bucket", ErrFiles, missing)
	}
	if !allowExtra && len(after) != len(oldObjs) {
		return fmt.Errorf("%w: the new bucket has %d objects, the old one %d", ErrFiles, len(after), len(oldObjs))
	}
	rep.Files.NewExists = true
	rep.Files.NewObjects = len(after)
	rep.Files.Verified = true
	return nil
}

// MinioStore is ObjectStore on a MinIO (S3) client. Copies are server side and
// keep the object's metadata and content type.
type MinioStore struct{ Client *minio.Client }

func (m MinioStore) BucketExists(ctx context.Context, bucket string) (bool, error) {
	return m.Client.BucketExists(ctx, bucket)
}

func (m MinioStore) MakeBucket(ctx context.Context, bucket string) error {
	return m.Client.MakeBucket(ctx, bucket, minio.MakeBucketOptions{})
}

func (m MinioStore) List(ctx context.Context, bucket string) ([]Object, error) {
	var out []Object
	for o := range m.Client.ListObjects(ctx, bucket, minio.ListObjectsOptions{Recursive: true}) {
		if o.Err != nil {
			return nil, o.Err
		}
		out = append(out, Object{Key: o.Key, Size: o.Size})
	}
	return out, nil
}

func (m MinioStore) Copy(ctx context.Context, srcBucket, dstBucket, key string) error {
	_, err := m.Client.CopyObject(ctx,
		minio.CopyDestOptions{Bucket: dstBucket, Object: key},
		minio.CopySrcOptions{Bucket: srcBucket, Object: key})
	return err
}
