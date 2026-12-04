//go:build (darwin && macfuse && cgo) || (linux && fuse3 && cgo) || (windows && winfsp && !cgo)

package drive

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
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
	defer f.reservePaths(name)()
	if f.deferProject != "" {
		defer f.queue.pinPaths(strings.TrimPrefix(name, "/"))()
	}
	if err := f.deferredMutation(name); err != nil {
		return fileStatus(err)
	}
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
			if f.deferProject != "" {
				return fileStatus(f.queue.discardDeferredFile(key))
			}
			if f.directDeletes {
				return -fuse.EBUSY
			}
			return fileStatus(f.queue.discardPending(key))
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	lookup := f.lookupFresh
	if f.deferProject != "" {
		lookup = f.lookup
	}
	entry, err := lookup(ctx, name)
	if err != nil {
		return fileStatus(err)
	}
	if entry.Directory {
		return -fuse.EISDIR
	}
	revision := entry.File.ListedRevision
	if revision == "" || revision == "*" {
		info, err := f.editableFile(ctx, key)
		if err != nil {
			return fileStatus(err)
		}
		revision = info.Revision
	}
	if f.directDeletes {
		err := f.store.(writeRemote).CommitDelete(ctx, key, revision)
		job := writeJob{Key: key}
		if err == nil {
			f.commitDirectDelete(job)
		} else {
			f.invalidateWrite(job)
		}
		return fileStatus(err)
	}
	if f.cloud != nil {
		return f.directoryResult(f.store.(writeRemote).CommitDelete(ctx, key, revision))
	}
	return fileStatus(f.queue.enqueue(writeJob{Key: key, Revision: revision}))
}

func (f *filesystem) Rename(from, to string) (status int) {
	if f.finderTrash && strings.HasPrefix(to, "/.Trashes/") {
		defer func() {
			if status != 0 {
				log.Printf("FreeSync: move %q to Trash: %v", from, fuse.Error(status))
			}
		}()
	}
	if !f.writable() {
		return -fuse.EROFS
	}
	if !visibleName(path.Base(to)) || to == "/" {
		return -fuse.EINVAL
	}
	defer f.reservePaths(from, to)()
	if err := f.deferredMutation(from, to); err != nil {
		return fileStatus(err)
	}
	defer func() {
		if status == 0 && from != to {
			f.moveMountAttributes(from, to)
		}
	}()
	if f.deferProject != "" {
		defer f.queue.pinPaths(strings.TrimPrefix(from, "/"), strings.TrimPrefix(to, "/"))()
	}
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
	if f.deferProject != "" {
		return fileStatus(f.renameDeferredFile(ctx, source, destination))
	}
	var sourcePending, destinationPending bool
	if f.queue != nil {
		_, sourcePending = f.queue.pending(source)
		_, destinationPending = f.queue.pending(destination)
		if destinationPending {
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
	if sourcePending {
		// The worker may have started publishing while we checked the target.
		// movePending revalidates that the source is still an unsent create.
		return fileStatus(f.queue.movePending(source, destination, revision))
	}
	info, err := f.editableFile(ctx, source)
	if err != nil {
		return fileStatus(err)
	}
	if mover, ok := f.store.(interface {
		MoveFile(context.Context, storage.FileInfo, string, string) error
	}); ok && f.deferProject == "" && !f.pendingDirectory(parentKey(destination)) {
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
	if mover, ok := f.queue.remote.(copyMoveRemote); f.deferProject == "" && ok && mover.CanCopyMove(info.Size) &&
		!f.pendingDirectory(parentKey(destination)) {
		err := f.queue.moveByCopy(ctx, writeJob{Key: destination, Revision: revision, Source: source,
			SourceRevision: info.Revision, Size: info.Size, Modified: info.LastModified})
		if !errors.Is(err, storage.ErrNativeMoveUnsupported) || errors.Is(err, errJournalUnavailable) {
			return fileStatus(err)
		}
	}
	return fileStatus(f.stageRename(ctx, info, destination, revision))
}

func (f *filesystem) stageRename(ctx context.Context, source storage.FileInfo, destination, revision string) error {
	body, err := os.CreateTemp(f.queue.dir, "upload-*")
	if err != nil {
		return err
	}
	if err := f.queue.reserveRename(source.Key, destination); err != nil {
		return f.queue.seal(body, err)
	}
	err = f.queue.withSpoolSize(body, source.Size, func() error { return f.download(ctx, source, body) })
	err = f.queue.seal(body, err)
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
