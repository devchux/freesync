//go:build (darwin && macfuse && cgo) || (linux && fuse3 && cgo) || (windows && winfsp && !cgo)

package drive

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"log"
	"math"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/devchux/freesync/internal/cache"
	"github.com/devchux/freesync/internal/storage"
	"github.com/winfsp/cgofuse/fuse"
)

type openFile struct {
	pattern     cache.ReadPattern
	info        storage.FileInfo
	local       *os.File
	edit        *workingEdit
	delta       *writeDelta
	cloud       *cloudEdit
	cloudWriter bool
}

type workingEdit struct {
	dirty                 bool
	writeErr              error
	snapshot              string
	append                bool
	checkpointID          string
	checkpointCurrent     bool
	checkpointChangedFrom int64
	checkpointUncertain   bool
}

func (f *filesystem) Create(name string, flags int, _ uint32) (int, uint64) {
	return f.openWritable(name, flags, true)
}

func (f *filesystem) openWritable(name string, flags int, create bool) (int, uint64) {
	if !f.writable() {
		return -fuse.EROFS, 0
	}
	defer f.reservePaths(name)()
	return f.beginEdit(name, flags, create)
}

func (f *filesystem) beginEdit(name string, flags int, create bool) (int, uint64) {
	if err := f.deferredMutation(name); err != nil {
		return fileStatus(err), 0
	}
	key := strings.TrimPrefix(name, "/")
	if key == "" || !visibleName(path.Base(name)) {
		return -fuse.EINVAL, 0
	}
	if f.activeEdit(key) != nil {
		return -fuse.EBUSY, 0
	}
	if f.cloud != nil {
		return f.beginCloudEdit(name, key, flags, create)
	}
	previous, job, err := f.queue.beginEdit(key)
	if errors.Is(err, errEditDirectory) && create && flags&fuse.O_EXCL != 0 {
		return -fuse.EEXIST, 0
	}
	if err != nil {
		return fileStatus(err), 0
	}
	opened := false
	defer func() {
		if !opened {
			f.queue.endEdit(key)
		}
	}()
	if previous != nil {
		defer previous.Close()
		if create && flags&fuse.O_EXCL != 0 {
			return -fuse.EEXIST, 0
		}
		if job.Symlink {
			return -fuse.ELOOP, 0
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	info := storage.FileInfo{Object: storage.Object{Key: key}}
	var missing bool
	if previous != nil {
		info = job.fileInfo()
	} else if job.ID != "" {
		if !create {
			return -fuse.ENOENT, 0
		}
		info.Revision, missing = job.Revision, true
	} else {
		info, missing, err = f.editInfo(ctx, name, key, create, flags)
		if err != nil {
			return fileStatus(err), 0
		}
	}
	truncate := flags&fuse.O_TRUNC != 0
	if f.directFiles != nil && previous == nil && (missing || truncate) && !f.hasPendingParent(key) {
		opened = true
		return 0, f.beginBufferedDirect(info, flags)
	}
	file, err := os.CreateTemp(f.queue.dir, "edit-*")
	if err != nil {
		return fileStatus(err), 0
	}
	var delta *writeDelta
	if !missing && !truncate {
		err = f.queue.withSpoolSize(file, info.Size, func() error {
			switch {
			case previous != nil && job.Delta != nil:
				delta = job.Delta.clone()
				return delta.copyTo(file, previous, job.Size)
			case previous != nil:
				_, err := io.Copy(file, previous)
				return err
			case f.deferProject == "" && info.Size > 0 && enableSparse(file) == nil:
				delta = &writeDelta{Preserved: info.Size}
				return file.Truncate(info.Size)
			default:
				return f.download(ctx, info, file)
			}
		})
	}
	if err != nil {
		file.Close()
		f.queue.removeSpoolFile(file.Name())
		return fileStatus(err), 0
	}
	opened = true
	return 0, f.addHandle(&openFile{info: info, local: file, delta: delta,
		edit: &workingEdit{dirty: missing || truncate, snapshot: job.ID, append: flags&fuse.O_APPEND != 0}})
}

func (f *filesystem) editInfo(ctx context.Context, name, key string, create bool, flags int) (storage.FileInfo, bool, error) {
	entry, err := f.lookupRecent(ctx, name)
	if create && errors.Is(err, fs.ErrNotExist) {
		parent, err := f.lookupRecent(ctx, path.Dir(name))
		if err != nil {
			return storage.FileInfo{}, false, err
		}
		if !parent.Directory {
			return storage.FileInfo{}, false, fuse.Error(-fuse.ENOTDIR)
		}
		return storage.FileInfo{Object: storage.Object{Key: key}}, true, nil
	}
	if err != nil {
		return storage.FileInfo{}, false, err
	}
	if entry.Directory {
		return storage.FileInfo{}, false, fuse.Error(-fuse.EISDIR)
	}
	if create && flags&fuse.O_EXCL != 0 {
		return storage.FileInfo{}, false, fs.ErrExist
	}
	if entry.File.Symlink {
		return storage.FileInfo{}, false, fuse.Error(-fuse.ELOOP)
	}
	info, err := f.editableFile(ctx, key)
	if err == nil && info.Symlink {
		err = fuse.Error(-fuse.ELOOP)
	}
	return info, false, err
}

func (f *filesystem) editableFile(ctx context.Context, key string) (storage.FileInfo, error) {
	info, err := f.store.Stat(ctx, key)
	if err == nil && (info.Revision == "" || info.Revision == "*") {
		err = errors.New("remote file has no usable revision")
	}
	return info, err
}

func (f *filesystem) download(ctx context.Context, info storage.FileInfo, body *os.File) error {
	if info.Size == 0 {
		return nil
	}
	buffer := make([]byte, min(info.Size, 4<<20))
	for offset := int64(0); offset < info.Size; {
		n, err := f.store.ReadRange(ctx, info, offset, buffer)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrUnexpectedEOF
		}
		if _, err := body.Write(buffer[:n]); err != nil {
			return err
		}
		offset += int64(n)
	}
	return nil
}

func (f *filesystem) handle(id uint64) *openFile {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.open[id]
}

func (f *filesystem) Write(name string, data []byte, offset int64, handle uint64) int {
	if !f.writable() {
		return -fuse.EROFS
	}
	file := f.handle(handle)
	if file != nil && file.cloudWriter {
		file.cloud.mu.Lock()
		defer file.cloud.mu.Unlock()
		return f.writeCloud(file.cloud, data, offset)
	}
	defer f.reserveHandle(name, handle)()
	file = f.handle(handle)
	if file == nil || file.edit == nil {
		return -fuse.EBADF
	}
	if file.edit.writeErr != nil {
		return fileStatus(file.edit.writeErr)
	}
	if file.edit.append {
		info, err := file.local.Stat()
		if err != nil {
			return fileStatus(err)
		}
		offset = info.Size()
	}
	if offset < 0 || offset > math.MaxInt64-int64(len(data)) {
		return -fuse.EINVAL
	}
	if len(data) != 0 {
		// Leave room for a durable snapshot while the draft remains open.
		info, err := file.local.Stat()
		if err != nil {
			return fileStatus(err)
		}
		_, available, err := spoolSpace(f.queue.dir)
		if err != nil {
			return fileStatus(err)
		}
		snapshot := uint64(max(info.Size(), offset+int64(len(data))))
		if file.delta != nil {
			snapshot = uint64(len(data))
			for _, span := range file.delta.Spans {
				snapshot += uint64(span.End - span.Start)
			}
		}
		if available < snapshot+uint64(len(data)) {
			return -fuse.ENOSPC
		}
	}
	var n int
	err := f.queue.withSpoolSize(file.local, offset+int64(len(data)), func() error {
		var err error
		n, err = file.local.WriteAt(data, offset)
		return err
	})
	if err != nil {
		if !errors.Is(err, errSpoolFull) {
			file.edit.writeErr = err
		}
		return fileStatus(err)
	}
	if n != 0 {
		if file.delta != nil {
			file.delta.mark(offset, offset+int64(n))
		}
		file.edit.markChanged(offset)
	}
	return n
}

func (f *filesystem) Flush(name string, handle uint64) int {
	if file := f.handle(handle); file != nil && file.cloud != nil {
		if !file.cloudWriter {
			return 0
		}
		file.cloud.mu.Lock()
		defer file.cloud.mu.Unlock()
		return fileStatus(f.publishCloud(file.cloud))
	}
	defer f.reserveHandle(name, handle)()
	return fileStatus(f.flush(f.handle(handle)))
}

func (f *filesystem) Fsync(name string, _ bool, handle uint64) int {
	return f.Flush(name, handle)
}

func (f *filesystem) flush(file *openFile) error {
	if file == nil || file.edit == nil {
		return nil
	}
	if file.edit.writeErr != nil {
		return file.edit.writeErr
	}
	if !file.edit.dirty {
		return nil
	}
	var id string
	var err error
	if file.delta == nil {
		id, err = f.queue.save(file.info.Key, file.info.Revision, file.edit.snapshot, file.local)
	} else {
		id, err = f.queue.saveSnapshot(file.info.Key, file.edit.snapshot, func() (writeJob, error) {
			return f.snapshotDelta(file)
		})
	}
	if err != nil {
		return err
	}
	file.edit.snapshot = id
	file.edit.dirty = false
	f.clearCheckpoint(file)
	return nil
}

func (f *filesystem) release(handle uint64) int {
	file := f.handle(handle)
	if file == nil {
		return 0
	}
	if file.cloud != nil {
		return f.releaseCloudHandle(handle, file)
	}
	var err error
	var handedOff, closed bool
	var retained string
	if file.edit != nil && file.edit.dirty && file.edit.writeErr == nil &&
		(file.delta == nil || f.canPublishPatch(file)) {
		retained = file.local.Name()
		_, err = f.queue.saveSnapshot(file.info.Key, file.edit.snapshot, func() (writeJob, error) {
			return f.queue.takeDraft(file, &retained, &closed)
		})
		handedOff = err == nil && retained != file.local.Name()
	} else {
		err = f.flush(file)
	}
	f.mu.Lock()
	delete(f.open, handle)
	f.mu.Unlock()
	if file.local != nil && !closed {
		err = errors.Join(err, file.local.Close())
	}
	if file.edit != nil {
		if err == nil {
			f.clearCheckpoint(file)
		}
		f.queue.endEdit(file.info.Key)
		if err == nil && !handedOff {
			err = f.queue.removeSpoolFile(file.local.Name())
		} else if err != nil {
			if retained == "" {
				retained = file.local.Name()
			}
			log.Printf("FreeSync could not queue %q. Local edit retained at %s", file.info.Key, retained)
		}
	}
	if file.edit != nil {
		f.mu.Lock()
		if err != nil || handedOff || file.edit.snapshot != "" {
			f.recordWriteResult(file.info.Key, err)
		}
		delete(f.writers, file.info.Key)
		f.writerEpoch++
		f.mu.Unlock()
	}
	return fileStatus(err)
}

func (f *filesystem) Truncate(name string, size int64, handle uint64) int {
	if !f.writable() {
		return -fuse.EROFS
	}
	if size < 0 {
		return -fuse.EINVAL
	}
	if file := f.handle(handle); f.cloud != nil || (file != nil && file.cloud != nil) {
		return f.truncateCloudHandle(name, size, handle)
	}
	defer f.reserveHandle(name, handle)()
	file := f.handle(handle)
	temporary := file == nil
	if temporary {
		flags := fuse.O_WRONLY
		if size == 0 {
			flags |= fuse.O_TRUNC
		}
		result, id := f.beginEdit(name, flags, false)
		if result != 0 {
			return result
		}
		if size == 0 {
			return f.release(id)
		}
		handle, file = id, f.handle(id)
	}
	if file.edit == nil {
		return -fuse.EBADF
	}
	if file.edit.writeErr != nil {
		return fileStatus(file.edit.writeErr)
	}
	err := f.queue.withSpoolSize(file.local, size, func() error { return file.local.Truncate(size) })
	if err == nil {
		if file.delta != nil {
			file.delta.truncate(size)
		}
		file.edit.markChanged(size)
	} else if !errors.Is(err, errSpoolFull) {
		file.edit.writeErr = err
	}
	if temporary {
		result := f.release(handle)
		if err == nil {
			return result
		}
	}
	return fileStatus(err)
}

func (f *filesystem) canPublishPatch(file *openFile) bool {
	remote, ok := f.queue.remote.(patchWriter)
	if !ok || !remote.PatchSupported() || !file.delta.fitsPatch() {
		return false
	}
	if limits, ok := remote.(interface{ CanPatchSize(int64) bool }); ok {
		info, err := file.local.Stat()
		return err == nil && limits.CanPatchSize(info.Size())
	}
	return true
}

func (f *filesystem) snapshotDelta(file *openFile) (writeJob, error) {
	info, err := file.local.Stat()
	if err != nil {
		return writeJob{}, err
	}
	if f.canPublishPatch(file) {
		return f.queue.stage(file.info.Key, file.info.Revision, info, file.delta.clone(), func(body *os.File) error {
			return file.delta.copyTo(body, file.local, info.Size())
		})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	reader := file.deltaReader(ctx, f.store, info.Size())
	return f.queue.stage(file.info.Key, file.info.Revision, info, nil, func(body *os.File) error {
		if info.Size() == 0 {
			return nil
		}
		buffer := make([]byte, min(info.Size(), 4<<20))
		_, err := io.CopyBuffer(body, io.NewSectionReader(reader, 0, info.Size()), buffer)
		return err
	})
}

func (file *openFile) deltaReader(ctx context.Context, store rangeReader, size int64) deltaReader {
	return deltaReader{ctx: ctx, store: store, base: file.info, size: size, local: file.local, delta: file.delta}
}

// takeDraft transfers a closed, durable draft to the journal without copying
// its contents. Any failure leaves the draft at the reported path.
func (q *writeQueue) takeDraft(file *openFile, retained *string, closed *bool) (writeJob, error) {
	info, err := file.local.Stat()
	if err != nil {
		return writeJob{}, err
	}
	checksum, err := stagedChecksum(file.local, info.Size())
	if err != nil {
		return writeJob{}, err
	}
	if err := file.local.Sync(); err != nil {
		return writeJob{}, err
	}
	*closed = true
	if err := file.local.Close(); err != nil {
		return writeJob{}, err
	}
	id := rand.Text()
	body := "upload-" + id
	name := filepath.Join(q.dir, body)
	if err := q.renameSpoolFile(file.local.Name(), name); err != nil {
		// A reader may still have the draft open on platforms that prevent
		// renaming open files. Fall back to an independent snapshot.
		draft, openErr := os.Open(file.local.Name())
		if openErr != nil {
			return writeJob{}, errors.Join(err, openErr)
		}
		defer draft.Close()
		if file.delta == nil {
			return q.snapshot(file.info.Key, file.info.Revision, draft)
		}
		return q.stage(file.info.Key, file.info.Revision, info, file.delta, func(body *os.File) error {
			return file.delta.copyTo(body, draft, info.Size())
		})
	}
	*retained = name
	if err := q.syncDirectory(); err != nil {
		return writeJob{}, err
	}
	return writeJob{ID: id, Key: file.info.Key, Revision: file.info.Revision, Body: body,
		Size: info.Size(), Modified: info.ModTime(), Delta: file.delta, Checksum: checksum}, nil
}
