//go:build (darwin && macfuse && cgo) || (linux && fuse3 && cgo) || (windows && winfsp && !cgo)

package drive

import (
	"context"
	"strings"
	"time"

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
	f.mutations.Lock()
	defer f.mutations.Unlock()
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
		if name == from || strings.HasPrefix(name, from+"/") {
			if to != "" {
				moved[to+strings.TrimPrefix(name, from)] = attrs
			}
			delete(f.attributes, name)
		} else if to != "" && (name == to || strings.HasPrefix(name, to+"/")) {
			delete(f.attributes, name)
		}
	}
	for name, attrs := range moved {
		f.attributes[name] = attrs
	}
}
