package tenantmove

import (
	"context"
	"errors"
	"sort"
	"sync"
)

// fakeStore is an in-memory ObjectStore. failAfter > 0 makes Copy fail once
// that many copies have succeeded.
type fakeStore struct {
	mu        sync.Mutex
	buckets   map[string]map[string][]byte
	copies    int
	failAfter int
}

func newFakeStore() *fakeStore { return &fakeStore{buckets: map[string]map[string][]byte{}} }

func (f *fakeStore) put(bucket, key string, data []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.buckets[bucket] == nil {
		f.buckets[bucket] = map[string][]byte{}
	}
	f.buckets[bucket][key] = append([]byte(nil), data...)
}

// snapshot returns bucket/key -> content, for comparing before and after.
func (f *fakeStore) snapshot(bucket string) map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]string{}
	for k, v := range f.buckets[bucket] {
		out[k] = string(v)
	}
	return out
}

func (f *fakeStore) BucketExists(_ context.Context, bucket string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.buckets[bucket]
	return ok, nil
}

func (f *fakeStore) MakeBucket(_ context.Context, bucket string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, ok := f.buckets[bucket]; ok {
		return errors.New("bucket exists")
	}
	f.buckets[bucket] = map[string][]byte{}
	return nil
}

func (f *fakeStore) List(_ context.Context, bucket string) ([]Object, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.buckets[bucket]
	if !ok {
		return nil, errors.New("no such bucket")
	}
	var out []Object
	for k, v := range b {
		out = append(out, Object{Key: k, Size: int64(len(v))})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

func (f *fakeStore) Copy(_ context.Context, src, dst, key string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failAfter > 0 && f.copies >= f.failAfter {
		return errors.New("simulated storage failure")
	}
	data, ok := f.buckets[src][key]
	if !ok {
		return errors.New("no such key")
	}
	if f.buckets[dst] == nil {
		return errors.New("no such bucket")
	}
	f.buckets[dst][key] = append([]byte(nil), data...)
	f.copies++
	return nil
}
