//go:build (darwin && macfuse && cgo) || (linux && fuse3 && cgo) || (windows && winfsp && !cgo)

package drive

import (
	"bytes"
	"context"
	"crypto/rand"
	"io"
	"io/fs"
	"log"
	"math"
	"os"
	"path"
	"sync"
	"sync/atomic"
	"time"

	"github.com/devchux/freesync/internal/service"
	"github.com/devchux/freesync/internal/storage"
	"github.com/winfsp/cgofuse/fuse"
)

type cloudWriteRemote interface {
	BeginWriteSession(context.Context, string, string) (string, error)
	StageWriteSession(context.Context, string, string, int64, int64, []byte) error
	ReadWriteSession(context.Context, string, string, int64, []byte) (int, error)
	PublishWriteSession(context.Context, string, string, int64) (string, error)
}

type bufferedDirectRemote interface {
	CommitBufferedFile(context.Context, string, string, string, io.ReadSeeker, bool) (string, error)
}

type smallCloudRemote interface {
	SmallFileSupported() bool
	CommitSmallFile(context.Context, string, string, string, []byte) (string, error)
}

const (
	cloudBlockSize      = 1 << 20
	cloudSmallFileLimit = 256 << 10
	cloudBufferBudget   = 16 << 20
)

// Each edit serializes its I/O. Lookup and readdir can read its attributes concurrently.
type cloudEdit struct {
	mu         sync.Mutex
	buffer     []byte
	buffered   bool
	commitID   string
	publishing bool
	closed     bool
	closeErr   error

	info              storage.FileInfo
	attributes        atomic.Pointer[storage.Object]
	session           string
	sequence          int64
	dirty, appendMode bool
	direct            bool
	draft             *os.File
	draftErr          error
}

func (f *filesystem) writable() bool { return f.queue != nil || f.cloud != nil }

func (e *cloudEdit) entry() service.DriveEntry {
	object := *e.attributes.Load()
	return service.DriveEntry{Name: path.Base(object.Key), File: object}
}

func (f *filesystem) beginCloudEdit(name, key string, flags int, create bool) (int, uint64) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	info, missing, err := f.editInfo(ctx, name, key, create, flags)
	if err != nil {
		return fileStatus(err), 0
	}
	edit := &cloudEdit{info: info, dirty: missing, appendMode: flags&fuse.O_APPEND != 0}
	object := info.Object
	truncated := flags&fuse.O_TRUNC != 0
	if missing || truncated {
		object.Size, object.LastModified = 0, time.Now()
		edit.dirty = true
		edit.buffered = f.smallFiles != nil
	}
	edit.attributes.Store(&object)
	if !edit.buffered {
		if err := f.startCloudSession(ctx, edit); err != nil {
			return fileStatus(err), 0
		}
		if truncated && !missing {
			if err := f.stageCloud(ctx, edit, 0, nil); err != nil {
				return fileStatus(err), 0
			}
		}
	}
	return 0, f.addHandle(&openFile{info: info, cloud: edit, cloudWriter: true})
}

func (f *filesystem) beginBufferedDirect(info storage.FileInfo, flags int) uint64 {
	edit := &cloudEdit{info: info, direct: true, buffered: true, dirty: true, appendMode: flags&fuse.O_APPEND != 0}
	object := info.Object
	object.Size, object.LastModified = 0, time.Now()
	edit.attributes.Store(&object)
	return f.addHandle(&openFile{info: info, cloud: edit, cloudWriter: true})
}

func (f *filesystem) hasPendingParent(key string) bool {
	for parent := parentKey(key); parent != ""; parent = parentKey(parent) {
		if f.pendingDirectory(parent) {
			return true
		}
	}
	return false
}

func (f *filesystem) startCloudSession(ctx context.Context, edit *cloudEdit) error {
	if edit.session != "" {
		return nil
	}
	id, err := f.cloud.BeginWriteSession(ctx, edit.info.Key, edit.info.Revision)
	if err != nil {
		return err
	}
	edit.session, edit.sequence = id, 0
	return nil
}

func (f *filesystem) stageCloud(ctx context.Context, edit *cloudEdit, offset int64, data []byte) error {
	if err := f.startCloudSession(ctx, edit); err != nil {
		return err
	}
	if err := f.cloud.StageWriteSession(ctx, edit.info.Key, edit.session, edit.sequence, offset, data); err != nil {
		return err
	}
	edit.sequence++
	edit.updateSize(offset, len(data))
	return nil
}

func (edit *cloudEdit) updateSize(offset int64, length int) {
	edit.dirty = true
	object := *edit.attributes.Load()
	if length == 0 {
		object.Size = offset
	} else {
		object.Size = max(object.Size, offset+int64(length))
	}
	object.LastModified = time.Now()
	edit.attributes.Store(&object)
}

func (f *filesystem) truncateCloud(edit *cloudEdit, size int64) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return f.modifyCloud(ctx, edit, size, nil)
}

func (f *filesystem) writeCloud(edit *cloudEdit, data []byte, offset int64) int {
	if edit.closed {
		return -fuse.EBADF
	}
	if edit.publishing {
		if err := f.publishCloud(edit); err != nil {
			return fileStatus(err)
		}
	}
	if edit.appendMode {
		offset = edit.attributes.Load().Size
	}
	if offset < 0 || offset > math.MaxInt64-int64(len(data)) {
		return -fuse.EINVAL
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	written := 0
	for written < len(data) {
		part := data[written:min(len(data), written+cloudBlockSize)]
		if err := f.modifyCloud(ctx, edit, offset+int64(written), part); err != nil {
			if written != 0 {
				return written
			}
			return fileStatus(err)
		}
		written += len(part)
	}
	return written
}

func (f *filesystem) readCloud(edit *cloudEdit, data []byte, offset int64) int {
	if edit.closeErr != nil {
		return fileStatus(edit.closeErr)
	}
	if offset < 0 {
		return -fuse.EINVAL
	}
	size := edit.attributes.Load().Size
	if offset >= size {
		return 0
	}
	data = data[:min(int64(len(data)), size-offset)]
	if edit.buffered {
		return copy(data, edit.buffer[offset:])
	}
	if edit.draft != nil {
		n, err := edit.draft.ReadAt(data, offset)
		if err != nil && err != io.EOF {
			return fileStatus(err)
		}
		return n
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	total := 0
	for total < len(data) {
		part := data[total:min(len(data), total+cloudBlockSize)]
		var n int
		var err error
		if edit.dirty {
			n, err = f.cloud.ReadWriteSession(ctx, edit.info.Key, edit.session, offset+int64(total), part)
		} else {
			n, err = f.store.ReadRange(ctx, edit.info, offset+int64(total), part)
		}
		if err == nil && n == 0 {
			err = io.ErrUnexpectedEOF
		}
		if err != nil {
			if total != 0 {
				return total
			}
			return fileStatus(err)
		}
		total += n
	}
	return total
}

func (f *filesystem) publishCloud(edit *cloudEdit) error {
	if edit.closed {
		return edit.closeErr
	}
	if edit.draftErr != nil {
		return edit.draftErr
	}
	if !edit.dirty {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if f.cloudUploads != nil {
		select {
		case f.cloudUploads <- struct{}{}:
			defer func() { <-f.cloudUploads }()
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	var revision string
	var err error
	replay := edit.publishing
	edit.publishing = true
	if edit.direct {
		if edit.commitID == "" {
			edit.commitID = rand.Text()
		}
		var body io.ReadSeeker = bytes.NewReader(edit.buffer)
		if edit.draft != nil {
			body = io.NewSectionReader(edit.draft, 0, edit.attributes.Load().Size)
		}
		revision, err = f.directFiles.CommitBufferedFile(ctx, edit.info.Key, edit.info.Revision, edit.commitID, body, replay)
	} else if edit.buffered {
		if edit.commitID == "" {
			edit.commitID = rand.Text()
		}
		revision, err = f.smallFiles.CommitSmallFile(ctx, edit.info.Key, edit.info.Revision, edit.commitID, edit.buffer)
	} else {
		revision, err = f.cloud.PublishWriteSession(ctx, edit.info.Key, edit.session, edit.sequence)
	}
	if err != nil {
		return err
	}
	if revision == "" {
		return fs.ErrInvalid
	}
	edit.info.Object = *edit.attributes.Load()
	edit.info.Revision = revision
	edit.session, edit.commitID, edit.dirty, edit.publishing = "", "", false, false
	f.freeCloudBuffer(edit)
	f.invalidateWrite(writeJob{Key: edit.info.Key})
	return nil
}

func (f *filesystem) modifyCloud(ctx context.Context, edit *cloudEdit, offset int64, data []byte) error {
	if edit.closed {
		return fuse.Error(-fuse.EBADF)
	}
	if edit.publishing {
		if err := f.publishCloud(edit); err != nil {
			return err
		}
	}
	if edit.buffered {
		size := offset
		if len(data) != 0 {
			size = max(int64(len(edit.buffer)), offset+int64(len(data)))
		}
		if size <= cloudSmallFileLimit && edit.session == "" && f.resizeCloudBuffer(edit, int(size)) {
			copy(edit.buffer[min(offset, size):], data)
			edit.updateSize(offset, len(data))
			return nil
		}
		if edit.direct {
			return f.modifyDirectDraft(ctx, edit, offset, data)
		}
		if err := f.spillCloudBuffer(ctx, edit); err != nil {
			return err
		}
	}
	if edit.direct {
		return f.modifyDirectDraft(ctx, edit, offset, data)
	}
	return f.stageCloud(ctx, edit, offset, data)
}

func (f *filesystem) modifyDirectDraft(ctx context.Context, edit *cloudEdit, offset int64, data []byte) error {
	if edit.draftErr != nil {
		return edit.draftErr
	}
	if edit.draft == nil {
		draft, err := os.CreateTemp(f.queue.dir, "edit-*")
		if err != nil {
			return err
		}
		if edit.buffered {
			_, err = draft.Write(edit.buffer)
		} else {
			err = f.download(ctx, edit.info, draft)
		}
		if err != nil {
			draft.Close()
			os.Remove(draft.Name())
			return err
		}
		edit.draft = draft
		f.freeCloudBuffer(edit)
	}
	var err error
	if len(data) == 0 {
		err = edit.draft.Truncate(offset)
	} else {
		_, err = edit.draft.WriteAt(data, offset)
	}
	if err == nil {
		edit.updateSize(offset, len(data))
	} else {
		edit.draftErr = err
	}
	return err
}

func (f *filesystem) resizeCloudBuffer(edit *cloudEdit, size int) bool {
	if size != 0 && edit.buffer == nil {
		select {
		case f.cloudBuffers <- struct{}{}:
			edit.buffer = make([]byte, 0, cloudSmallFileLimit)
		default:
			return false
		}
	}
	if size > len(edit.buffer) {
		clear(edit.buffer[len(edit.buffer):size])
	}
	edit.buffer = edit.buffer[:size]
	return true
}

func (f *filesystem) freeCloudBuffer(edit *cloudEdit) {
	if edit.buffer != nil {
		edit.buffer = nil
		<-f.cloudBuffers
	}
	edit.buffered = false
}

func (f *filesystem) spillCloudBuffer(ctx context.Context, edit *cloudEdit) error {
	if err := f.startCloudSession(ctx, edit); err != nil {
		return err
	}
	if edit.info.Revision != "" && edit.sequence == 0 {
		if err := f.cloud.StageWriteSession(ctx, edit.info.Key, edit.session, edit.sequence, 0, nil); err != nil {
			return err
		}
		edit.sequence++
	}
	if len(edit.buffer) != 0 {
		if err := f.cloud.StageWriteSession(ctx, edit.info.Key, edit.session, edit.sequence, 0, edit.buffer); err != nil {
			return err
		}
		edit.sequence++
	}
	f.freeCloudBuffer(edit)
	return nil
}

func (f *filesystem) truncateCloudHandle(name string, size int64, handle uint64) int {
	file := f.handle(handle)
	if file == nil {
		flags := fuse.O_WRONLY
		if size == 0 {
			flags |= fuse.O_TRUNC
		}
		status, id := f.openWritable(name, flags, false)
		if status != 0 {
			return status
		}
		file = f.handle(id)
		if size == 0 {
			return f.releaseCloudHandle(id, file)
		}
		file.cloud.mu.Lock()
		err := f.truncateCloud(file.cloud, size)
		file.cloud.mu.Unlock()
		status = f.releaseCloudHandle(id, file)
		if err != nil {
			return fileStatus(err)
		}
		return status
	}
	if !file.cloudWriter {
		return -fuse.EBADF
	}
	file.cloud.mu.Lock()
	defer file.cloud.mu.Unlock()
	return fileStatus(f.truncateCloud(file.cloud, size))
}

func (f *filesystem) releaseCloudHandle(handle uint64, file *openFile) int {
	var err error
	if file.cloudWriter {
		file.cloud.mu.Lock()
		defer file.cloud.mu.Unlock()
		if !file.cloud.closed {
			err = f.publishCloud(file.cloud)
			file.cloud.closed, file.cloud.closeErr = true, err
			f.freeCloudBuffer(file.cloud)
			if draft := file.cloud.draft; draft != nil {
				draft.Close()
				if err == nil {
					os.Remove(draft.Name())
				} else {
					log.Printf("FreeSync could not publish %q. Local edit retained at %s", file.info.Key, draft.Name())
				}
				file.cloud.draft = nil
			}
			if file.cloud.direct {
				f.queue.endEdit(file.info.Key)
			}
		}
	}
	f.mu.Lock()
	delete(f.open, handle)
	if file.cloudWriter && f.writers[file.info.Key] == file {
		delete(f.writers, file.info.Key)
	}
	f.mu.Unlock()
	return fileStatus(err)
}
