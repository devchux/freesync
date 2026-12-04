//go:build (darwin && macfuse && cgo) || (linux && fuse3 && cgo) || (windows && winfsp && !cgo)

package drive

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"strings"
	"time"

	"github.com/devchux/freesync/internal/service"
	"github.com/devchux/freesync/internal/storage"
	"github.com/winfsp/cgofuse/fuse"
)

func (f *filesystem) reservePaths(names ...string) func() {
	for i, name := range names {
		names[i] = strings.TrimPrefix(path.Clean("/"+name), "/")
	}
	f.pathMu.Lock()
	for {
		var wait <-chan struct{}
		for held, done := range f.reserved {
			for _, key := range names {
				if key == "" || held == "" || pathWithin(key, held) || pathWithin(held, key) {
					wait = done
					break
				}
			}
			if wait != nil {
				break
			}
		}
		if wait == nil {
			break
		}
		f.pathMu.Unlock()
		<-wait
		f.pathMu.Lock()
	}
	if f.reserved == nil {
		f.reserved = make(map[string]chan struct{})
	}
	done := make(chan struct{})
	for _, key := range names {
		f.reserved[key] = done
	}
	f.pathMu.Unlock()
	return func() {
		f.pathMu.Lock()
		for _, key := range names {
			delete(f.reserved, key)
		}
		close(done)
		f.pathMu.Unlock()
	}
}

func (f *filesystem) reserveHandle(name string, handle uint64) func() {
	if file := f.handle(handle); file != nil && file.info.Key != "" {
		name = file.info.Key
	}
	return f.reservePaths(name)
}

func (f *filesystem) Open(name string, flags int) (int, uint64) {
	if flags&(fuse.O_ACCMODE|fuse.O_TRUNC) != fuse.O_RDONLY {
		return f.openWritable(name, flags, false)
	}
	if f.writable() {
		defer f.reservePaths(name)()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	entry, err := f.lookup(ctx, name)
	if err != nil {
		return fileStatus(err), 0
	}
	if entry.Directory {
		return -fuse.EISDIR, 0
	}
	if entry.File.Symlink {
		return -fuse.ELOOP, 0
	}
	if edit := f.activeEdit(entry.File.Key); edit != nil && edit.cloud != nil {
		return 0, f.addHandle(&openFile{cloud: edit.cloud})
	}
	if f.queue != nil {
		if edit := f.activeEdit(entry.File.Key); edit != nil && edit.local != nil {
			if local, err := os.Open(edit.local.Name()); err == nil {
				return 0, f.addHandle(&openFile{info: edit.info, local: local, delta: edit.delta})
			}
		}
		local, job, err := f.queue.localFile(entry.File.Key)
		if err == nil {
			return 0, f.addHandle(&openFile{info: job.fileInfo(), local: local, delta: job.Delta})
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return fileStatus(err), 0
		}
	}
	file, err := f.cachedFileInfo(ctx, entry.File.Key)
	if err != nil {
		return fileStatus(err), 0
	}
	if file.Symlink {
		return -fuse.ELOOP, 0
	}
	return 0, f.addHandle(&openFile{info: file})
}

func (f *filesystem) Read(_ string, buffer []byte, offset int64, handle uint64) int {
	file := f.handle(handle)
	if file == nil {
		return -fuse.EBADF
	}
	if file.cloud != nil {
		file.cloud.mu.Lock()
		defer file.cloud.mu.Unlock()
		return f.readCloud(file.cloud, buffer, offset)
	}
	if file.delta != nil {
		defer f.reservePaths(file.info.Key)()
		if f.handle(handle) != file {
			return -fuse.EBADF
		}
		info, err := file.local.Stat()
		if err != nil {
			return fileStatus(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		n, err := file.deltaReader(ctx, f.store, info.Size()).ReadAt(buffer, offset)
		if err != nil && err != io.EOF {
			return fileStatus(err)
		}
		return n
	}
	if file.local != nil {
		n, err := file.local.ReadAt(buffer, offset)
		if err != nil && err != io.EOF {
			return fileStatus(err)
		}
		return n
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var n int
	var err error
	if f.reader != nil {
		n, err = f.reader.Read(ctx, file.info, &file.pattern, offset, buffer)
	} else {
		n, err = f.store.ReadRange(ctx, file.info, offset, buffer)
	}
	if errors.Is(err, storage.ErrFileChanged) {
		f.invalidateWrite(writeJob{Key: file.info.Key})
	}
	if err != nil {
		return fileStatus(err)
	}
	return n
}

func (f *filesystem) addHandle(file *openFile) uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.next++
	f.open[f.next] = file
	if file.edit != nil || file.cloudWriter {
		f.writers[file.info.Key] = file
		f.writerEpoch++
	}
	return f.next
}

func (f *filesystem) activeEdit(key string) *openFile {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.writers[key]
}

func (f *filesystem) Release(name string, handle uint64) int {
	if file := f.handle(handle); file != nil && file.cloud != nil {
		return f.releaseCloudHandle(handle, file)
	}
	defer f.reserveHandle(name, handle)()
	return f.release(handle)
}

func (file *openFile) entry() service.DriveEntry {
	if file.cloud != nil {
		return file.cloud.entry()
	}
	object := file.info.Object
	if file.local != nil {
		if info, err := file.local.Stat(); err == nil {
			object.Size, object.LastModified = info.Size(), info.ModTime()
		}
	}
	return service.DriveEntry{Name: path.Base(object.Key), File: object}
}
