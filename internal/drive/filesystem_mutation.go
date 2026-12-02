//go:build (darwin && macfuse && cgo) || (linux && fuse3 && cgo) || (windows && winfsp && !cgo)

package drive

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/devchux/freesync/internal/storage"
	"github.com/winfsp/cgofuse/fuse"
)

func (f *filesystem) Unlink(name string) (status int) {
	if !f.writable() {
		return -fuse.EROFS
	}
	f.mutations.Lock()
	defer f.mutations.Unlock()
	defer func() {
		if status == 0 {
			f.moveMountAttributes(name, "")
		}
	}()
	key := strings.TrimPrefix(name, "/")
	if f.activeEdit(key) != nil {
		return -fuse.EBUSY
	}
	if f.queue != nil {
		if job, ok := f.queue.pending(key); ok {
			if job.Directory {
				return -fuse.EISDIR
			}
			return fileStatus(f.queue.discardPending(key))
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	entry, err := f.lookupFresh(ctx, name)
	if err != nil {
		return fileStatus(err)
	}
	if entry.Directory {
		return -fuse.EISDIR
	}
	info, err := f.editableFile(ctx, key)
	if err != nil {
		return fileStatus(err)
	}
	if f.cloud != nil {
		return f.directoryResult(f.store.(writeRemote).CommitDelete(ctx, key, info.Revision))
	}
	return fileStatus(f.queue.enqueue(writeJob{Key: key, Revision: info.Revision}))
}

func (f *filesystem) Rename(from, to string) (status int) {
	if !f.writable() {
		return -fuse.EROFS
	}
	if !visibleName(path.Base(to)) || to == "/" {
		return -fuse.EINVAL
	}
	f.mutations.Lock()
	defer f.mutations.Unlock()
	defer func() {
		if status == 0 && from != to {
			f.moveMountAttributes(from, to)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	entry, err := f.lookupRecent(ctx, from)
	if err != nil {
		return fileStatus(err)
	}
	if from == to {
		return 0
	}
	if entry.Directory {
		return f.renameDirectory(ctx, from, to)
	}
	source, destination := strings.TrimPrefix(from, "/"), strings.TrimPrefix(to, "/")
	if f.activeEdit(source) != nil || f.activeEdit(destination) != nil {
		return -fuse.EBUSY
	}
	if f.queue != nil {
		if _, ok := f.queue.pending(destination); ok {
			return -fuse.EBUSY
		}
	}
	parent, err := f.lookupRecent(ctx, path.Dir(to))
	if err != nil {
		return fileStatus(err)
	}
	if !parent.Directory {
		return -fuse.ENOTDIR
	}
	var revision string
	target, err := f.lookupRecent(ctx, to)
	switch {
	case err == nil:
		if target.Directory {
			return -fuse.EISDIR
		}
		info, err := f.editableFile(ctx, destination)
		if err != nil {
			return fileStatus(err)
		}
		revision = info.Revision
	case !errors.Is(err, fs.ErrNotExist):
		return fileStatus(err)
	}
	if f.queue != nil {
		if _, ok := f.queue.pending(source); ok {
			return fileStatus(f.queue.movePending(source, destination, revision))
		}
	}
	info, err := f.editableFile(ctx, source)
	if err != nil {
		return fileStatus(err)
	}
	if mover, ok := f.store.(interface {
		MoveFile(context.Context, storage.FileInfo, string, string) error
	}); ok && !f.pendingDirectory(parentKey(destination)) {
		if f.cloud != nil {
			return f.directoryResult(mover.MoveFile(ctx, info, destination, revision))
		}
		if err := f.queue.reserveRename(source, destination); err != nil {
			return fileStatus(err)
		}
		err := mover.MoveFile(ctx, info, destination, revision)
		f.queue.releaseRename(source, destination)
		if !errors.Is(err, storage.ErrNativeMoveUnsupported) {
			f.invalidateWrite(writeJob{Key: destination, Source: source})
			return fileStatus(err)
		}
	}
	if f.queue == nil {
		return -fuse.ENOTSUP
	}
	if mover, ok := f.queue.remote.(copyMoveRemote); ok && mover.CanCopyMove(info.Size) &&
		!f.pendingDirectory(parentKey(destination)) {
		err := f.moveByCopy(ctx, writeJob{Key: destination, Revision: revision, Source: source,
			SourceRevision: info.Revision, Size: info.Size, Modified: info.LastModified})
		if !errors.Is(err, storage.ErrNativeMoveUnsupported) || errors.Is(err, errJournalUnavailable) {
			return fileStatus(err)
		}
	}
	return fileStatus(f.stageRename(ctx, info, destination, revision))
}

// moveByCopy releases the mount lock only after the durable job reserves
// both paths. Unrelated operations can continue during provider I/O.
func (f *filesystem) moveByCopy(ctx context.Context, job writeJob) error {
	unlocked := false
	err := f.queue.moveByCopy(ctx, job, func() {
		f.mutations.Unlock()
		unlocked = true
	})
	if unlocked {
		f.mutations.Lock()
	}
	return err
}

func (f *filesystem) stageRename(ctx context.Context, source storage.FileInfo, destination, revision string) error {
	body, err := os.CreateTemp(f.queue.dir, "upload-*")
	if err != nil {
		return err
	}
	if err := f.queue.reserveRename(source.Key, destination); err != nil {
		return f.queue.seal(body, err)
	}
	f.mutations.Unlock()
	err = f.queue.seal(body, f.download(ctx, source, body))
	f.mutations.Lock()
	f.queue.releaseRename(source.Key, destination)
	if err != nil {
		return err
	}
	job := writeJob{Key: destination, Revision: revision, Source: source.Key, SourceRevision: source.Revision,
		Body: filepath.Base(body.Name()), Symlink: source.Symlink, Size: source.Size, Modified: source.LastModified}
	if err := f.queue.enqueue(job); err != nil {
		if errors.Is(err, errJournalUnavailable) {
			return fmt.Errorf("local rename data retained at %s: %w", body.Name(), err)
		}
		f.queue.removeBody(job)
		return err
	}
	return nil
}
