//go:build (darwin && macfuse && cgo) || (linux && fuse3 && cgo) || (windows && winfsp && !cgo)

package drive

import (
	"context"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/devchux/freesync/internal/service"
	"github.com/devchux/freesync/internal/storage"
	"github.com/winfsp/cgofuse/fuse"
)

type mountAttributes struct {
	mode               *uint32
	accessed, modified *fuse.Timespec
}

func (f *filesystem) Chmod(name string, mode uint32) int {
	return f.updateMountAttributes(name, func(attrs *mountAttributes) {
		// FreeSync has a single mount owner. Retain ordinary permission bits.
		permissions := mode & 0o777
		attrs.mode = &permissions
	})
}

func (f *filesystem) Utimens(name string, times []fuse.Timespec) int {
	if len(times) != 2 {
		return -fuse.EINVAL
	}
	return f.updateMountAttributes(name, func(attrs *mountAttributes) {
		now := fuse.NewTimespec(time.Now())
		for i, target := range []**fuse.Timespec{&attrs.accessed, &attrs.modified} {
			value := times[i]
			switch value.Nsec {
			case fuse.UTIME_OMIT:
				continue
			case fuse.UTIME_NOW:
				value = now
			}
			*target = &value
		}
	})
}

func (f *filesystem) updateMountAttributes(name string, update func(*mountAttributes)) int {
	if !f.writable() {
		return -fuse.EROFS
	}
	defer f.reservePaths(name)()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := f.lookup(ctx, name); err != nil {
		return fileStatus(err)
	}
	f.attributeMu.Lock()
	defer f.attributeMu.Unlock()
	if f.attributes == nil {
		f.attributes = make(map[string]mountAttributes)
	}
	attrs := f.attributes[name]
	update(&attrs)
	f.attributes[name] = attrs
	return 0
}

func (f *filesystem) applyMountAttributes(name string, stat *fuse.Stat_t) {
	f.attributeMu.RLock()
	attrs := f.attributes[name]
	f.attributeMu.RUnlock()
	if attrs.mode != nil {
		stat.Mode = stat.Mode&^0o777 | *attrs.mode
	}
	if attrs.accessed != nil {
		stat.Atim = *attrs.accessed
	}
	if attrs.modified != nil {
		stat.Mtim = *attrs.modified
	}
}

func (f *filesystem) moveMountAttributes(from, to string) {
	f.attributeMu.Lock()
	defer f.attributeMu.Unlock()
	moved := make(map[string]mountAttributes)
	for name, attrs := range f.attributes {
		if pathWithin(name, from) {
			if to != "" {
				moved[to+strings.TrimPrefix(name, from)] = attrs
			}
			delete(f.attributes, name)
		} else if to != "" && pathWithin(name, to) {
			delete(f.attributes, name)
		}
	}
	for name, attrs := range moved {
		f.attributes[name] = attrs
	}
}

func (f *filesystem) Getattr(name string, stat *fuse.Stat_t, handle uint64) int {
	if file := f.handle(handle); file != nil {
		f.setAttributes(stat, file.entry())
		f.applyMountAttributes(name, stat)
		return 0
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	entry, err := f.lookup(ctx, name)
	if err != nil {
		return fileStatus(err)
	}
	if err := f.resolveSymlinkType(ctx, &entry); err != nil {
		return fileStatus(err)
	}
	if entry.Directory && entry.File.LastModified.IsZero() && name != "/" {
		if source, ok := f.store.(interface {
			DirectoryInfo(context.Context, string) (storage.FileInfo, error)
		}); ok {
			key := strings.TrimPrefix(name, "/") + "/"
			info, err := f.metadata.LoadCoalesced(ctx, key, func() (storage.FileInfo, error) {
				return catalogLoad(ctx, f, "file:"+key, func() (storage.FileInfo, error) {
					return source.DirectoryInfo(ctx, key)
				})
			})
			if err == nil {
				entry.File = info.Object
			}
		}
	}
	f.setAttributes(stat, entry)
	f.applyMountAttributes(name, stat)
	return 0
}

func (f *filesystem) setAttributes(stat *fuse.Stat_t, entry service.DriveEntry) {
	if runtime.GOOS != "windows" {
		stat.Uid, stat.Gid = uint32(os.Getuid()), uint32(os.Getgid())
	}
	modified := entry.File.LastModified
	if !modified.IsZero() {
		stat.Mtim = fuse.NewTimespec(modified)
		stat.Ctim = stat.Mtim
		stat.Atim = stat.Mtim
		stat.Birthtim = stat.Mtim
	}
	if created := entry.File.Created; created != nil && !created.IsZero() {
		stat.Birthtim = fuse.NewTimespec(*created)
	}
	if entry.Directory {
		stat.Mode = fuse.S_IFDIR | 0o555
		stat.Nlink = 2
		if f.writable() {
			stat.Mode = fuse.S_IFDIR | 0o700
		}
		return
	}
	stat.Mode = fuse.S_IFREG | 0o444
	if f.writable() {
		stat.Mode = fuse.S_IFREG | 0o600
	}
	if entry.File.Symlink {
		stat.Mode = fuse.S_IFLNK | 0o777
	}
	stat.Nlink = 1
	stat.Size = entry.File.Size
}
