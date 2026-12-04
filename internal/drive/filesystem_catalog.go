//go:build (darwin && macfuse && cgo) || (linux && fuse3 && cgo) || (windows && winfsp && !cgo)

package drive

import (
	"context"
	"io/fs"
	"maps"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/devchux/freesync/internal/service"
	"github.com/winfsp/cgofuse/fuse"
)

func (f *filesystem) refresh() {
	f.catalogMu.Lock()
	defer f.catalogMu.Unlock()
	f.catalogEpoch++
	if f.disk != nil {
		f.disk.Clear()
	}
	if f.directories != nil {
		f.directories.Clear()
	}
	if f.metadata != nil {
		f.metadata.Clear()
	}
	if f.reader != nil {
		f.reader.Clear()
	}
}

func (f *filesystem) invalidateWrite(job writeJob) {
	f.changeWriteCatalog(job, nil, false)
}

func (f *filesystem) commitDirectDelete(job writeJob) {
	f.updateWriteCatalog(job, nil, false, true)
}

func (f *filesystem) commitQueuedWrite(job writeJob, replay bool) {
	if job.Body == "" && !job.Directory || job.CopyMove {
		f.invalidateWrite(job)
		return
	}
	entry := job.entry()
	f.changeWriteCatalog(job, &entry, job.Directory && !replay)
}

func (f *filesystem) changeWriteCatalog(job writeJob, committed *service.DriveEntry, newDirectory bool) {
	f.updateWriteCatalog(job, committed, newDirectory, false)
}

func (f *filesystem) updateWriteCatalog(job writeJob, committed *service.DriveEntry, newDirectory, deleted bool) {
	if len(job.Tree) > 0 {
		f.refresh()
		return
	}
	f.catalogMu.Lock()
	defer f.catalogMu.Unlock()
	f.catalogEpoch++
	for _, key := range []string{job.Key, job.Source} {
		if key == "" {
			continue
		}
		dir := parentKey(key)
		if committed == nil && !deleted {
			f.directories.Delete(dir)
		} else {
			f.directories.Update(dir, func(index *directoryIndex) {
				index.mu.Lock()
				defer index.mu.Unlock()
				if committed != nil && key == job.Key {
					index.byName[committed.Name] = *committed
				} else {
					delete(index.byName, path.Base(key))
				}
			})
		}
		f.metadata.Delete(key)
		if f.disk != nil {
			f.disk.DeleteMetadata("file:" + key)
			f.disk.DeleteMetadata("dir:" + parentKey(key))
			f.disk.DeleteMetadata("dir:" + key)
		}
		if job.Directory {
			f.metadata.Delete(key + "/")
			if f.disk != nil {
				f.disk.DeleteMetadata("file:" + key + "/")
			}
			f.directories.Delete(key)
		}
	}
	if newDirectory {
		// A newly created directory starts empty. A replay may already have children.
		_, _ = f.directories.Load(job.Key, func() (*directoryIndex, error) {
			return indexDirectory(nil), nil
		})
	}
}

func (f *filesystem) listRemoteDirectory(ctx context.Context, dir string) ([]service.DriveEntry, error) {
	start := time.Now()
	entries, err := f.store.ReadDir(ctx, dir)
	f.listNanos.Add(uint64(time.Since(start)))
	if err != nil {
		f.listErrors.Add(1)
	}
	f.listCalls.Add(1)
	return entries, err
}

type directoryIndex struct {
	mu     sync.RWMutex
	byName map[string]service.DriveEntry
}

func indexDirectory(entries []service.DriveEntry) *directoryIndex {
	index := &directoryIndex{byName: make(map[string]service.DriveEntry, len(entries))}
	for _, entry := range entries {
		index.byName[entry.Name] = entry
	}
	return index
}

func (f *filesystem) readDirectory(ctx context.Context, dir string) (*directoryIndex, error) {
	return f.directories.LoadCoalesced(ctx, dir, func() (*directoryIndex, error) {
		entries, err := catalogLoad(ctx, f, "dir:"+dir, func() ([]service.DriveEntry, error) {
			return f.listRemoteDirectory(ctx, dir)
		})
		if err != nil {
			return nil, err
		}
		return indexDirectory(entries), nil
	})
}

func catalogLoad[V any](ctx context.Context, f *filesystem, key string, fetch func() (V, error)) (V, error) {
	if f.disk == nil || f.metadataTTL <= 0 {
		return fetch()
	}
	f.catalogMu.Lock()
	epoch := f.catalogEpoch
	var value V
	hit := f.disk.Metadata(ctx, key, f.metadataTTL, &value)
	f.catalogMu.Unlock()
	if hit {
		return value, nil
	}
	checked := time.Now()
	value, err := fetch()
	if err == nil {
		f.catalogMu.Lock()
		if f.catalogEpoch == epoch {
			f.disk.PutMetadata(ctx, key, checked, value)
		}
		f.catalogMu.Unlock()
	}
	return value, err
}

func (f *filesystem) pendingDirectory(key string) bool {
	if key == "" || f.queue == nil {
		return false
	}
	job, ok := f.queue.pending(key)
	return ok && job.Directory
}

func (f *filesystem) lookupRecent(ctx context.Context, name string) (service.DriveEntry, error) {
	return f.lookup(ctx, name)
}

func (f *filesystem) visibleStoredName(name string) bool {
	// Finder must be able to enumerate every stored child before it can
	// permanently remove a directory, including existing macOS sidecars.
	return visibleName(name) || f.directDeletes && runtime.GOOS == "darwin"
}

func visibleName(name string) bool {
	if runtime.GOOS == "darwin" && (strings.HasPrefix(name, "._") || name == ".DS_Store") {
		return false
	}
	if runtime.GOOS != "windows" {
		return true
	}
	return filepath.IsLocal(name) && !strings.ContainsAny(name, `<>:"\|?*`) &&
		!strings.HasSuffix(name, ".") && !strings.HasSuffix(name, " ") &&
		strings.IndexFunc(name, func(r rune) bool { return r < 32 }) < 0
}

func (f *filesystem) localEntry(key string) (service.DriveEntry, bool) {
	if file := f.activeEdit(key); file != nil {
		return file.entry(), true
	}
	if f.queue == nil {
		return service.DriveEntry{}, false
	}
	job, ok := f.queue.pending(key)
	if job.CopyMove {
		return service.DriveEntry{}, false
	}
	if ok && job.Key == key && (job.Body != "" || job.Directory) {
		return job.entry(), true
	}
	// A queued delete or rename source hides the remote entry.
	return service.DriveEntry{}, ok
}

func (f *filesystem) lookup(ctx context.Context, name string) (service.DriveEntry, error) {
	return f.lookupEntry(ctx, name, f.readDirectory)
}

func (f *filesystem) lookupFresh(ctx context.Context, name string) (service.DriveEntry, error) {
	return f.lookupEntry(ctx, name, func(ctx context.Context, dir string) (*directoryIndex, error) {
		entries, err := f.listRemoteDirectory(ctx, dir)
		if err != nil {
			return nil, err
		}
		return indexDirectory(entries), nil
	})
}

func (f *filesystem) lookupEntry(ctx context.Context, name string, list func(context.Context, string) (*directoryIndex, error)) (service.DriveEntry, error) {
	if name == "/" {
		return service.DriveEntry{Directory: true}, nil
	}
	key := strings.TrimPrefix(name, "/")
	dir := strings.TrimPrefix(path.Dir(name), "/")
	if f.deferProject != "" && f.queue.hidesDeferredDirectory(dir) {
		return service.DriveEntry{}, fs.ErrNotExist
	}
	if f.visibleStoredName(path.Base(name)) && f.writable() {
		if entry, handled := f.localEntry(key); handled {
			if entry.Name == "" {
				return service.DriveEntry{}, fs.ErrNotExist
			}
			return entry, nil
		}
	}
	if f.pendingDirectory(dir) {
		return service.DriveEntry{}, fs.ErrNotExist
	}
	index, err := list(ctx, dir)
	if err != nil {
		return service.DriveEntry{}, err
	}
	base := path.Base(name)
	index.mu.RLock()
	entry, found := index.byName[base]
	index.mu.RUnlock()
	if found && f.visibleStoredName(base) {
		return entry, nil
	}
	return service.DriveEntry{}, fs.ErrNotExist
}

func (f *filesystem) entries(ctx context.Context, dir string) ([]service.DriveEntry, error) {
	var jobs []writeJob
	var pending bool
	if f.queue != nil {
		pending, jobs = f.queue.changes(dir)
	}
	merged := make(map[string]service.DriveEntry)
	if !pending {
		index, err := f.readDirectory(ctx, dir)
		if err != nil {
			return nil, err
		}
		if f.queue != nil {
			_, jobs = f.queue.changes(dir)
		}
		index.mu.RLock()
		merged = maps.Clone(index.byName)
		index.mu.RUnlock()
	}
	for _, job := range jobs {
		if job.Source != "" && parentKey(job.Source) == dir {
			delete(merged, path.Base(job.Source))
		}
		if job.Key == "" || parentKey(job.Key) != dir {
			continue
		}
		if job.Body != "" || job.Directory {
			entry := job.entry()
			merged[entry.Name] = entry
		} else {
			delete(merged, path.Base(job.Key))
		}
	}
	f.mu.Lock()
	for key, file := range f.writers {
		if parentKey(key) != dir {
			continue
		}
		entry := file.entry()
		merged[entry.Name] = entry
	}
	f.mu.Unlock()
	entries := make([]service.DriveEntry, 0, len(merged))
	for _, entry := range merged {
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	return entries, nil
}

func (f *filesystem) Readdir(name string, fill func(string, *fuse.Stat_t, int64) bool, _ int64, _ uint64) int {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	entry, err := f.lookup(ctx, name)
	if err != nil {
		return fileStatus(err)
	}
	if !entry.Directory {
		return -fuse.ENOTDIR
	}
	entries, err := f.entries(ctx, strings.TrimPrefix(name, "/"))
	if err != nil {
		return fileStatus(err)
	}
	if !fill(".", nil, 0) || !fill("..", nil, 0) {
		return 0
	}
	for _, entry := range entries {
		if f.visibleStoredName(entry.Name) && !fill(entry.Name, nil, 0) {
			break
		}
	}
	return 0
}

// reservePaths claims all paths together, including their subtrees. The
// reservation stays in place across remote calls and the local state change.
