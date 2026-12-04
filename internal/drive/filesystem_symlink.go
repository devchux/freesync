//go:build (darwin && macfuse && cgo) || (linux && fuse3 && cgo) || (windows && winfsp && !cgo)

package drive

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/devchux/freesync/internal/service"
	"github.com/devchux/freesync/internal/storage"
	"github.com/winfsp/cgofuse/fuse"
)

func (f *filesystem) Symlink(target, name string) int {
	if !f.writable() {
		return -fuse.EROFS
	}
	if !storage.ValidSymlinkTarget(target) || name == "/" || !visibleName(path.Base(name)) {
		return -fuse.EINVAL
	}
	defer f.reservePaths(name)()
	if err := f.deferredMutation(name); err != nil {
		return fileStatus(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	parent, err := f.lookupRecent(ctx, path.Dir(name))
	if err != nil {
		return fileStatus(err)
	}
	if !parent.Directory {
		return -fuse.ENOTDIR
	}
	lookup := f.lookupFresh
	if f.deferProject != "" {
		lookup = f.lookup
	}
	if _, err := lookup(ctx, name); err == nil {
		return -fuse.EEXIST
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fileStatus(err)
	}

	key := strings.TrimPrefix(name, "/")
	if f.queue == nil {
		remote, ok := f.store.(interface {
			CreateSymlink(context.Context, string, string, string) error
		})
		if !ok {
			return -fuse.ENOTSUP
		}
		return f.directoryResult(remote.CreateSymlink(ctx, key, rand.Text(), target))
	}
	body, err := os.CreateTemp(f.queue.dir, "upload-*")
	if err != nil {
		return fileStatus(err)
	}
	err = f.queue.withSpoolSize(body, int64(len(target)), func() error {
		_, err := body.WriteString(target)
		return err
	})
	var checksum string
	if err == nil {
		checksum, err = stagedChecksum(body, int64(len(target)))
	}
	if err := f.queue.seal(body, err); err != nil {
		return fileStatus(err)
	}
	job := writeJob{Key: key, Body: filepath.Base(body.Name()), Checksum: checksum, Size: int64(len(target)), Modified: time.Now(), Symlink: true}
	if err := f.queue.enqueue(job); err != nil {
		if !errors.Is(err, errJournalUnavailable) {
			f.queue.removeBody(job)
		}
		return fileStatus(err)
	}
	return 0
}

func (f *filesystem) cachedFileInfo(ctx context.Context, key string) (storage.FileInfo, error) {
	return f.metadata.Load(key, func() (storage.FileInfo, error) {
		return catalogLoad(ctx, f, "file:"+key, func() (storage.FileInfo, error) {
			return f.store.Stat(ctx, key)
		})
	})
}

func (f *filesystem) resolveSymlinkType(ctx context.Context, entry *service.DriveEntry) error {
	if entry.Directory || entry.File.Symlink || entry.File.Size <= 0 || entry.File.Size > storage.MaxSymlinkSize {
		return nil
	}
	direct, ok := f.store.(interface{ SymlinkMetadataInStat() bool })
	if !ok || !direct.SymlinkMetadataInStat() {
		return nil
	}
	if _, local := f.localEntry(entry.File.Key); local {
		return nil
	}
	file, err := f.cachedFileInfo(ctx, entry.File.Key)
	if err == nil && file.Symlink {
		entry.File = file.Object
	}
	return err
}

func (f *filesystem) Readlink(name string) (int, string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	entry, err := f.lookup(ctx, name)
	if err != nil {
		return fileStatus(err), ""
	}
	if entry.Directory {
		return -fuse.EINVAL, ""
	}
	key := entry.File.Key
	if f.queue != nil {
		body, job, err := f.queue.localFile(key)
		if err == nil {
			defer body.Close()
			if !job.Symlink {
				return -fuse.EINVAL, ""
			}
			data, err := io.ReadAll(io.LimitReader(body, storage.MaxSymlinkSize+1))
			return symlinkResult(data, err)
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return fileStatus(err), ""
		}
	}
	file, err := f.cachedFileInfo(ctx, key)
	if err != nil {
		return fileStatus(err), ""
	}
	if !file.Symlink {
		return -fuse.EINVAL, ""
	}
	if file.Size <= 0 || file.Size > storage.MaxSymlinkSize {
		return -fuse.EIO, ""
	}
	data := make([]byte, file.Size)
	n, err := f.store.ReadRange(ctx, file, 0, data)
	if err == nil && n != len(data) {
		err = io.ErrUnexpectedEOF
	}
	return symlinkResult(data, err)
}

func symlinkResult(data []byte, err error) (int, string) {
	if err != nil {
		return fileStatus(err), ""
	}
	target := string(data)
	if !storage.ValidSymlinkTarget(target) {
		return -fuse.EIO, ""
	}
	return 0, target
}
