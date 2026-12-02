//go:build (darwin && macfuse && cgo) || (linux && fuse3 && cgo) || (windows && winfsp && !cgo)

package drive

import (
	"context"
	"errors"
	"io/fs"
	"path"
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
	if key == "." || !fs.ValidPath(key) || !visibleName(path.Base(name)) {
		return -fuse.EINVAL
	}
	defer f.reservePaths(name)()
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
			job := writeJob{Key: key, Directory: true}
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
	if f.cloud != nil {
		f.mu.Lock()
		defer f.mu.Unlock()
		for name := range f.writers {
			if pathWithin(name, key) {
				return true
			}
		}
		return false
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
