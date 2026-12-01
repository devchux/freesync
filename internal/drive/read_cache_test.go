package drive

import (
	"bytes"
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/devchux/freesync/internal/cache"
	"github.com/devchux/freesync/internal/storage"
)

type testRangeReader func(context.Context, storage.FileInfo, int64, []byte) (int, error)

func (r testRangeReader) ReadRange(ctx context.Context, file storage.FileInfo, offset int64, data []byte) (int, error) {
	return r(ctx, file, offset, data)
}

func TestCachedReaderReadsRangesConcurrentlyAndSeparatesRevisions(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var calls atomic.Int32
	second := make(chan struct{})
	r := cachedReader{
		memory: cache.New[rangeKey, []byte](time.Minute, 4),
		slots:  make(chan struct{}, 4), lifetime: ctx,
		store: testRangeReader(func(ctx context.Context, file storage.FileInfo, offset int64, data []byte) (int, error) {
			if calls.Add(1) == 2 {
				close(second)
			}
			select {
			case <-second:
			case <-ctx.Done():
				return 0, ctx.Err()
			}
			for i := range data {
				data[i] = file.Revision[0] + byte(offset/readBlockSize)
			}
			return len(data), nil
		}),
	}
	file := storage.FileInfo{Object: storage.Object{Key: "file", Size: 2 * readBlockSize}, Revision: "1"}
	var pattern readPattern
	data := make([]byte, 2)
	if _, err := r.read(ctx, file, &pattern, readBlockSize-1, data); err != nil || !bytes.Equal(data, []byte("12")) {
		t.Fatalf("cross-block read = %q, %v", data, err)
	}
	if _, err := r.read(ctx, file, &pattern, 0, data); err != nil || !bytes.Equal(data, []byte("11")) || calls.Load() != 2 {
		t.Fatalf("cached read = %q, %v with %d range calls", data, err, calls.Load())
	}
	file.Revision = "2"
	if _, err := r.read(ctx, file, &pattern, 0, data); err != nil || !bytes.Equal(data, []byte("22")) || calls.Load() != 3 {
		t.Fatalf("new revision read = %q, %v with %d range calls", data, err, calls.Load())
	}
}
