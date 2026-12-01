package drive

import (
	"context"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/devchux/freesync/internal/chunks"
	"github.com/devchux/freesync/internal/storage"
)

type byteSpan struct {
	Start int64
	End   int64
}

// writeDelta describes which bytes a sparse working file owns. Unwritten
// bytes come from the base until Preserved, and read as zeros after it.
type writeDelta struct {
	Preserved int64
	Spans     []byteSpan
}

func (d *writeDelta) clone() *writeDelta {
	return &writeDelta{Preserved: d.Preserved, Spans: slices.Clone(d.Spans)}
}

func (d *writeDelta) mark(start, end int64) {
	first := 0
	for first < len(d.Spans) && d.Spans[first].End < start {
		first++
	}
	last := first
	for last < len(d.Spans) && d.Spans[last].Start <= end {
		start = min(start, d.Spans[last].Start)
		end = max(end, d.Spans[last].End)
		last++
	}
	d.Spans = slices.Replace(d.Spans, first, last, byteSpan{Start: start, End: end})
}

func (d *writeDelta) truncate(size int64) {
	d.Preserved = min(d.Preserved, size)
	for i, span := range d.Spans {
		if span.Start >= size {
			d.Spans = d.Spans[:i]
			break
		}
		d.Spans[i].End = min(span.End, size)
	}
}

func (d *writeDelta) fitsPatch() bool {
	// Leave room in the request limit for base64 expansion and offsets.
	var size int64
	for _, span := range d.Spans {
		size += span.End - span.Start
		if size > 16<<20 {
			return false
		}
	}
	return len(d.Spans) <= 4096
}

func (d *writeDelta) copyTo(dst *os.File, src io.ReaderAt, size int64) error {
	if err := enableSparse(dst); err != nil {
		return err
	}
	for _, span := range d.Spans {
		reader := io.NewSectionReader(src, span.Start, span.End-span.Start)
		if _, err := dst.Seek(span.Start, io.SeekStart); err != nil {
			return err
		}
		if n, err := io.Copy(dst, reader); err != nil {
			return err
		} else if n != span.End-span.Start {
			return io.ErrUnexpectedEOF
		}
	}
	return dst.Truncate(size)
}

type rangeReader interface {
	ReadRange(context.Context, storage.FileInfo, int64, []byte) (int, error)
}

type deltaReader struct {
	ctx   context.Context
	store rangeReader
	base  storage.FileInfo
	size  int64
	local io.ReaderAt
	delta *writeDelta
}

func (r deltaReader) ReadAt(buffer []byte, offset int64) (int, error) {
	if offset < 0 {
		return 0, os.ErrInvalid
	}
	if len(buffer) == 0 {
		return 0, nil
	}
	if offset >= r.size {
		return 0, io.EOF
	}
	end := offset + min(int64(len(buffer)), r.size-offset)
	readGap := func(from, to int64) error {
		if from >= to {
			return nil
		}
		clear(buffer[from-offset : to-offset])
		to = min(to, r.delta.Preserved)
		if from >= to {
			return nil
		}
		part := buffer[from-offset : to-offset]
		n, err := r.store.ReadRange(r.ctx, r.base, from, part)
		if err == nil && n != len(part) {
			return io.ErrUnexpectedEOF
		}
		return err
	}
	cursor := offset
	for _, span := range r.delta.Spans {
		if span.End <= offset {
			continue
		}
		if span.Start >= end {
			break
		}
		start, stop := max(offset, span.Start), min(end, span.End)
		if err := readGap(cursor, start); err != nil {
			return int(cursor - offset), err
		}
		n, err := r.local.ReadAt(buffer[start-offset:stop-offset], start)
		if err != nil {
			return int(start-offset) + n, err
		}
		cursor = stop
	}
	if err := readGap(cursor, end); err != nil {
		return int(cursor - offset), err
	}
	if end-offset < int64(len(buffer)) {
		return int(end - offset), io.EOF
	}
	return len(buffer), nil
}

type patchWriter interface {
	PatchSupported() bool
	CommitPatch(context.Context, string, string, string, chunks.Patch) error
}

func (q *writeQueue) applyDelta(ctx context.Context, job writeJob, body *os.File) error {
	remote, ok := q.remote.(patchWriter)
	if !ok {
		return os.ErrPermission
	}
	patch := chunks.Patch{Size: job.Size, Preserved: job.Delta.Preserved}
	for _, span := range job.Delta.Spans {
		data := make([]byte, span.End-span.Start)
		if _, err := body.ReadAt(data, span.Start); err != nil {
			return err
		}
		patch.Edits = append(patch.Edits, chunks.Edit{Offset: span.Start, Data: data})
	}
	if reporter, ok := remote.(interface {
		CommitPatchWithProgress(context.Context, string, string, string, chunks.Patch, func(int64, int64)) error
	}); ok {
		return reporter.CommitPatchWithProgress(ctx, job.Key, job.Revision, job.ID, patch, q.uploadProgress(job))
	}
	return remote.CommitPatch(ctx, job.Key, job.Revision, job.ID, patch)
}

func validDelta(job writeJob) bool {
	delta := job.Delta
	if delta == nil {
		return true
	}
	if job.Body == "" || job.Revision == "" || strings.TrimSpace(job.Revision) == "*" || job.Source != "" ||
		job.Size < 0 || delta.Preserved < 0 || delta.Preserved > job.Size {
		return false
	}
	var end int64
	for _, span := range delta.Spans {
		if span.Start < end || span.End <= span.Start || span.End > job.Size {
			return false
		}
		end = span.End
	}
	return delta.fitsPatch()
}
