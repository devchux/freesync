package cache

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/devchux/freesync/internal/storage"
	"golang.org/x/sync/errgroup"
)

const readBlockSize int64 = 1 << 20

type rangeKey struct {
	file   storage.FileInfo
	offset int64
}

type RangeSource interface {
	ReadRange(context.Context, storage.FileInfo, int64, []byte) (int, error)
}

type Reader struct {
	store    RangeSource
	disk     *Disk
	memory   *Cache[rangeKey, []byte]
	slots    chan struct{}
	prefetch chan struct{}
	lifetime context.Context
}

func NewReader(ctx context.Context, store RangeSource, disk *Disk, ttl time.Duration) *Reader {
	return &Reader{lifetime: ctx, store: store, disk: disk, memory: New[rangeKey, []byte](ttl, 32), slots: make(chan struct{}, 4), prefetch: make(chan struct{}, 1)}
}

func (r *Reader) Clear() {
	r.memory.Clear()
}

func (r *Reader) block(ctx context.Context, file storage.FileInfo, offset int64) ([]byte, error) {
	key := rangeKey{file: file, offset: offset}
	return r.memory.Load(key, func() ([]byte, error) {
		length := min(file.Size-offset, readBlockSize)
		diskKey := fmt.Sprintf("%x", sha256.Sum256(fmt.Appendf(nil, "%q %q %d %d %d", file.Key, file.Revision, file.Size, file.LastModified.UnixNano(), offset)))
		if r.disk != nil {
			if data := r.disk.Block(ctx, diskKey); int64(len(data)) == length {
				return data, nil
			}
		}
		select {
		case r.slots <- struct{}{}:
			defer func() { <-r.slots }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		data := make([]byte, length)
		n, err := r.store.ReadRange(ctx, file, offset, data)
		if err != nil {
			return nil, err
		}
		if n != len(data) {
			return nil, io.ErrUnexpectedEOF
		}
		if r.disk != nil {
			r.disk.PutBlock(ctx, diskKey, data)
		}
		return data, nil
	})
}

type ReadPattern struct {
	mu         sync.Mutex
	end        int64
	sequential bool
}

func (r *Reader) Read(ctx context.Context, file storage.FileInfo, pattern *ReadPattern, offset int64, buffer []byte) (int, error) {
	if file.Revision == "" || (r.disk == nil && !r.memory.Enabled()) || offset < 0 {
		return r.store.ReadRange(ctx, file, offset, buffer)
	}
	if offset >= file.Size || len(buffer) == 0 {
		return 0, nil
	}
	end := offset + min(int64(len(buffer)), file.Size-offset)
	first := offset / readBlockSize * readBlockSize
	group, reads := errgroup.WithContext(ctx)
	group.SetLimit(4)
	for block := first; block < end && reads.Err() == nil; {
		start := block
		stop := start + min(readBlockSize, end-start)
		block = stop
		group.Go(func() error {
			data, err := r.block(reads, file, start)
			if err != nil {
				return err
			}
			from := max(offset, start)
			copy(buffer[from-offset:stop-offset], data[from-start:stop-start])
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		return 0, err
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	pattern.mu.Lock()
	sequential := pattern.sequential && offset == pattern.end
	pattern.sequential, pattern.end = true, end
	pattern.mu.Unlock()
	// Start prefetching near the end of a block after a contiguous read.
	last := (end - 1) / readBlockSize * readBlockSize
	if sequential && end-last >= readBlockSize/2 && file.Size-last > readBlockSize {
		select {
		case r.prefetch <- struct{}{}:
			go func() {
				defer func() { <-r.prefetch }()
				ctx, cancel := context.WithTimeout(r.lifetime, 10*time.Second)
				defer cancel()
				_, _ = r.block(ctx, file, last+readBlockSize)
			}()
		default:
		}
	}
	return int(end - offset), nil
}
