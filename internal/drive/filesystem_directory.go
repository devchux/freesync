//go:build (darwin && macfuse && cgo) || (linux && fuse3 && cgo) || (windows && winfsp && !cgo)

package drive

import (
	"context"
	"errors"
	"io/fs"
	"log"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/devchux/freesync/internal/storage"
	"github.com/winfsp/cgofuse/fuse"
)

type directoryWriter interface {
	MakeDirectory(context.Context, string) error
	RemoveDirectory(context.Context, string) error
}

type directoryRenamer interface {
	RenameDirectory(context.Context, string, string) error
}

// prepareFinderTrash provisions a per-user destination before reporting the
// mount ready. Trash moves use the same journal as any other directory rename.
func (f *filesystem) prepareFinderTrash() {
	const root = "/.Trashes"
	status := f.Mkdir(root, 0o733)
	if status != 0 && status != -fuse.EEXIST {
		log.Printf("FreeSync: prepare Finder Trash: %v", fuse.Error(status))
		return
	}
	if status := f.Chmod(root, 0o733); status != 0 {
		log.Printf("FreeSync: set Finder Trash permissions: %v", fuse.Error(status))
		return
	}
	if status := f.Mkdir(root+"/"+strconv.Itoa(os.Getuid()), 0o700); status != 0 && status != -fuse.EEXIST {
		log.Printf("FreeSync: prepare user Trash: %v", fuse.Error(status))
	}
}

func (f *filesystem) Mkdir(name string, _ uint32) int {
	return f.mutateDirectory(name, true)
}

func (f *filesystem) Rmdir(name string) int {
	return f.mutateDirectory(name, false)
}

func (f *filesystem) mutateDirectory(name string, create bool) (status int) {
	if !f.writable() {
		return -fuse.EROFS
	}
	writer, ok := f.store.(directoryWriter)
	if !ok {
		return -fuse.ENOTSUP
	}
	key := strings.TrimPrefix(name, "/")
	base := path.Base(name)
	if key == "." || !fs.ValidPath(key) || !f.visibleStoredName(base) || create && !visibleName(base) {
		return -fuse.EINVAL
	}
	defer f.reservePaths(name)()
	if f.deferProject != "" {
		defer f.queue.pinPaths(key)()
	}
	if err := f.deferredMutation(name); err != nil {
		return fileStatus(err)
	}
	defer func() {
		if !create && status == 0 {
			f.moveMountAttributes(name, "")
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if create {
		_, err := f.lookupRecent(ctx, name)
		if err == nil {
			return -fuse.EEXIST
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return fileStatus(err)
		}
		parent, err := f.lookupRecent(ctx, path.Dir(name))
		if err != nil {
			return fileStatus(err)
		}
		if !parent.Directory {
			return -fuse.ENOTDIR
		}
		if f.directoryBusy(key) {
			return -fuse.EBUSY
		}
		if f.cloud != nil {
			err := writer.MakeDirectory(ctx, key)
			job := writeJob{Key: key, Directory: true, Modified: time.Now()}
			if err == nil {
				entry := job.entry()
				f.changeWriteCatalog(job, &entry, true)
			} else {
				f.cloudWriteError(key, err)
			}
			return fileStatus(err)
		}
		return fileStatus(f.queue.enqueue(writeJob{Key: key, Directory: true, Modified: time.Now()}))
	}
	if f.directDeletes {
		if f.directoryBusy(key) {
			return -fuse.EBUSY
		}
		err := writer.RemoveDirectory(ctx, key)
		if errors.Is(err, fs.ErrNotExist) {
			err = nil // An implicit S3 directory disappears with its last object.
		}
		job := writeJob{Key: key, Directory: true}
		if err == nil {
			f.commitDirectDelete(job)
		} else {
			f.invalidateWrite(job)
		}
		if errors.Is(err, storage.ErrDirectoryNotEmpty) {
			return -fuse.ENOTEMPTY
		}
		return fileStatus(err)
	}
	if f.deferProject != "" {
		return f.removeDeferredDirectory(ctx, name, key)
	}
	entry, err := f.lookupFresh(ctx, name)
	if err != nil {
		return fileStatus(err)
	}
	if !entry.Directory {
		return -fuse.ENOTDIR
	}
	if f.directoryBusy(key) {
		return -fuse.EBUSY
	}
	return f.directoryResult(writer.RemoveDirectory(ctx, key))
}

func (f *filesystem) renameDirectory(ctx context.Context, from, to string) int {
	source, dest := strings.TrimPrefix(from, "/"), strings.TrimPrefix(to, "/")
	if !fs.ValidPath(dest) || dest == "." || pathsNested(source, dest) {
		return -fuse.EINVAL
	}
	if f.deferProject != "" {
		if renamer, ok := f.store.(directoryRenamer); ok && f.autoPublish &&
			!f.directoryBusy(source) && !f.directoryBusy(dest) {
			// A staged destination parent must publish before the backend can
			// rename into it. Keep that dependency in the deferred journal.
			if _, pending := f.queue.pending(parentKey(dest)); !pending {
				err := renamer.RenameDirectory(ctx, source, dest)
				if !errors.Is(err, storage.ErrNativeMoveUnsupported) {
					return f.directoryResult(err)
				}
			}
		}
		return f.renameDeferredDirectory(ctx, to, source, dest)
	}
	if f.directoryBusy(source) || f.directoryBusy(dest) {
		return -fuse.EBUSY
	}
	if renamer, ok := f.store.(directoryRenamer); ok {
		err := renamer.RenameDirectory(ctx, source, dest)
		if !errors.Is(err, storage.ErrNativeMoveUnsupported) {
			return f.directoryResult(err)
		}
	}
	if f.queue == nil {
		return -fuse.ENOTSUP
	}
	planner, ok := f.store.(interface {
		PlanDirectoryMove(context.Context, string, string) ([]storage.MoveObject, error)
	})
	if !ok {
		return -fuse.ENOTSUP
	}
	parent, err := f.lookupFresh(ctx, path.Dir(to))
	if err != nil {
		return fileStatus(err)
	}
	if !parent.Directory {
		return -fuse.ENOTDIR
	}
	plan, err := planner.PlanDirectoryMove(ctx, source, dest)
	if err != nil {
		return fileStatus(err)
	}
	return f.directoryResult(f.queue.moveByCopy(ctx, writeJob{Key: dest, Source: source, Tree: plan}))
}

func (f *filesystem) directoryResult(err error) int {
	if errors.Is(err, storage.ErrDirectoryNotEmpty) {
		return -fuse.ENOTEMPTY
	}
	if err == nil {
		f.refresh()
	}
	return fileStatus(err)
}

func (f *filesystem) directoryBusy(key string) bool {
	if f.cloud != nil || f.autoPublish {
		f.mu.Lock()
		for name := range f.writers {
			if pathWithin(name, key) {
				f.mu.Unlock()
				return true
			}
		}
		f.mu.Unlock()
		if f.cloud != nil {
			return false
		}
	}
	f.queue.mu.Lock()
	defer f.queue.mu.Unlock()
	prefix := key + "/"
	for held := range f.queue.held {
		if held == key || strings.HasPrefix(held, prefix) {
			return true
		}
	}
	for _, job := range f.queue.jobs {
		if (!job.Blocked || job.Directory) && (job.reserves(key) || strings.HasPrefix(job.Key, prefix) ||
			job.Source == key || strings.HasPrefix(job.Source, prefix)) {
			return true
		}
	}
	return false
}
