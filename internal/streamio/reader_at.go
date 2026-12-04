package streamio

import (
	"io"
	"sync"
)

// ReaderAt uses native random access when available. The fallback
// serializes seeks and reads and requires exclusive access to the stream.
func ReaderAt(source io.ReadSeeker) io.ReaderAt {
	if reader, ok := source.(io.ReaderAt); ok {
		return reader
	}
	return &seekingReaderAt{source: source}
}

type seekingReaderAt struct {
	source io.ReadSeeker
	mu     sync.Mutex
}

func (r *seekingReaderAt) ReadAt(p []byte, offset int64) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, err := r.source.Seek(offset, io.SeekStart); err != nil {
		return 0, err
	}
	return io.ReadFull(r.source, p)
}
