//go:build (darwin && macfuse && cgo) || (linux && fuse3 && cgo) || (windows && winfsp && !cgo)

package drive

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/devchux/freesync/internal/cache"
	"github.com/devchux/freesync/internal/service"
	"github.com/devchux/freesync/internal/storage"
	"github.com/winfsp/cgofuse/fuse"
)

type driveReader interface {
	ReadDir(context.Context, string) ([]service.DriveEntry, error)
	Stat(context.Context, string) (storage.FileInfo, error)
	ReadRange(context.Context, storage.FileInfo, int64, []byte) (int, error)
}

type filesystem struct {
	fuse.FileSystemBase
	store        driveReader
	directories  *cache.Cache[string, []service.DriveEntry]
	recentDirs   *cache.Cache[string, []service.DriveEntry]
	metadata     *cache.Cache[string, storage.FileInfo]
	reader       *cache.Reader
	disk         *cache.Disk
	metadataTTL  time.Duration
	catalogMu    sync.Mutex
	catalogEpoch uint64
	mu           sync.Mutex
	next         uint64
	open         map[uint64]*openFile
	queue        *writeQueue
	cloud        cloudWriteRemote
	smallFiles   smallCloudRemote
	directFiles  bufferedDirectRemote
	cloudBuffers chan struct{}
	cloudUploads chan struct{}
	mutations    sync.Mutex
	attributeMu  sync.RWMutex
	attributes   map[string]mountAttributes
	writers      map[string]*openFile
	stopWrites   func()
	onMount      func()
}

func mount(ctx context.Context, store MountStorage, location, options, runtimeName string, writes *WriteConfig, cacheConfig cache.Config, ready func(string)) (err error) {
	files := &filesystem{store: store, open: make(map[uint64]*openFile), writers: make(map[string]*openFile)}
	if writes != nil {
		files.cloud, _ = store.(cloudWriteRemote)
		if files.cloud != nil {
			cacheConfig.DiskPath = ""
			if small, ok := store.(smallCloudRemote); ok && small.SmallFileSupported() {
				files.smallFiles = small
			}
		} else {
			files.directFiles, _ = store.(bufferedDirectRemote)
		}
		if files.cloud != nil || files.directFiles != nil {
			files.cloudUploads = make(chan struct{}, 8)
		}
		if files.smallFiles != nil || files.directFiles != nil {
			files.cloudBuffers = make(chan struct{}, cloudBufferBudget/cloudSmallFileLimit)
		}
	}
	files.directories = cache.New[string, []service.DriveEntry](cacheConfig.MetadataTTL, 64)
	files.metadata = cache.New[string, storage.FileInfo](cacheConfig.MetadataTTL, 1024)
	files.metadataTTL = cacheConfig.MetadataTTL
	if cacheConfig.DiskPath != "" {
		disk, err := cache.OpenDisk(cacheConfig.DiskPath)
		if err != nil {
			log.Printf("Open mount cache: %v", err)
		} else {
			files.disk = disk
			defer disk.Close()
		}
	}
	lifetime, cancelReads := context.WithCancel(ctx)
	defer cancelReads()
	files.reader = cache.NewReader(lifetime, store, files.disk, cacheConfig.DataTTL)

	if runtime.GOOS == "windows" {
		options += ",FileInfoTimeout=0,DirInfoTimeout=0"
	} else {
		options += ",attr_timeout=0,entry_timeout=0,negative_timeout=0"
	}
	mode := "read-only"
	if writes != nil {
		if !store.WritableMount() {
			return errors.New("this storage does not support writable mounting")
		}
		files.recentDirs = cache.New[string, []service.DriveEntry](2*time.Second, 64)
		if files.cloud == nil {
			queue, err := openWriteQueue(writes.SpoolDir, store, writes.Database)
			if err != nil {
				return err
			}
			files.queue = queue
			queue.invalidate = files.invalidateWrite
			defer func() {
				if files.stopWrites != nil {
					files.stopWrites()
				}
				queue.close()
			}()
		}
		mode = "writable"
		if runtime.GOOS != "windows" {
			options += ",default_permissions"
		}
	} else {
		options = "ro," + options
	}
	host := fuse.NewFileSystemHost(files)
	if ready != nil {
		finished := make(chan struct{})
		defer close(finished)
		files.onMount = func() {
			ready(location)
			go func() {
				select {
				case <-ctx.Done():
					host.Unmount()
				case <-finished:
				}
			}()
		}
	}
	if runtime.GOOS == "linux" {
		host.SetDirectIO(true)
	}
	if files.writable() {
		host.SetCapOpenTrunc(true)
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			if recovered != "cgofuse: cannot find FUSE" && recovered != "cgofuse: cannot find winfsp" {
				panic(recovered)
			}
			err = fmt.Errorf("%s runtime is required for mounting", runtimeName)
		}
	}()
	fmt.Fprintf(os.Stderr, "Mounting %s drive at %s. Press Ctrl+C to stop.\n", mode, location)
	if !host.Mount(location, []string{"-o", options}) {
		return fmt.Errorf("could not mount FreeSync at %s", location)
	}
	return nil
}

func (f *filesystem) refresh() {
	f.catalogMu.Lock()
	defer f.catalogMu.Unlock()
	f.catalogEpoch++
	if f.disk != nil {
		f.disk.Clear()
	}
	for _, listings := range []*cache.Cache[string, []service.DriveEntry]{f.directories, f.recentDirs} {
		if listings != nil {
			listings.Clear()
		}
	}
	if f.metadata != nil {
		f.metadata.Clear()
	}
	if f.reader != nil {
		f.reader.Clear()
	}
}

func (f *filesystem) invalidateWrite(job writeJob) {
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
		f.directories.Delete(parentKey(key))
		f.recentDirs.Delete(parentKey(key))
		f.metadata.Delete(key)
		if f.disk != nil {
			f.disk.DeleteMetadata("file:" + key)
			f.disk.DeleteMetadata("dir:" + parentKey(key))
			f.disk.DeleteMetadata("dir:" + key)
		}
		if job.Directory {
			f.directories.Delete(key)
			f.recentDirs.Delete(key)
		}
	}
}

func (f *filesystem) readMountCommands() {
	input := bufio.NewScanner(os.Stdin)
	for input.Scan() {
		if strings.TrimSpace(input.Text()) == "refresh" {
			f.refresh()
			fmt.Fprintln(os.Stderr, "FreeSync cache cleared. Reopen the directory or refresh it in your file manager.")
		}
	}
}

func (f *filesystem) readDirectory(ctx context.Context, dir string) ([]service.DriveEntry, error) {
	if !f.directories.Enabled() && f.recentDirs.Enabled() {
		return f.readRecentDirectory(ctx, dir)
	}
	return f.directories.Load(dir, func() ([]service.DriveEntry, error) {
		return catalogLoad(ctx, f, "dir:"+dir, func() ([]service.DriveEntry, error) {
			return f.store.ReadDir(ctx, dir)
		})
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

func (f *filesystem) readRecentDirectory(ctx context.Context, dir string) ([]service.DriveEntry, error) {
	return f.recentDirs.Load(dir, func() ([]service.DriveEntry, error) {
		return f.store.ReadDir(ctx, dir)
	})
}

func (f *filesystem) pendingDirectory(key string) bool {
	if key == "" || f.queue == nil {
		return false
	}
	job, ok := f.queue.pending(key)
	return ok && job.Directory
}

func (f *filesystem) lookupRecent(ctx context.Context, name string) (service.DriveEntry, error) {
	return f.lookupEntry(ctx, name, f.readRecentDirectory)
}

func (f *filesystem) Init() {
	if f.onMount != nil {
		defer f.onMount()
	} else if f.directories != nil {
		fmt.Fprintln(os.Stderr, "Type refresh and press Enter to clear the mount cache.")
		go f.readMountCommands()
	}
	if f.queue == nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	f.stopWrites = func() {
		cancel()
		<-done
	}
	go func() {
		defer close(done)
		f.queue.run(ctx)
	}()
}

func (f *filesystem) Statfs(_ string, stats *fuse.Statfs_t) int {
	if f.queue == nil {
		return -fuse.ENOSYS
	}
	total, available, err := spoolSpace(f.queue.dir)
	if err != nil {
		return fileStatus(err)
	}
	const blockSize = 4096
	stats.Bsize = blockSize
	stats.Frsize = blockSize
	stats.Blocks = total / blockSize
	// A save keeps the draft and upload snapshot on disk at the same time.
	stats.Bavail = available / 2 / blockSize
	stats.Bfree = stats.Bavail
	return 0
}

func fileStatus(err error) int {
	var mountErr fuse.Error
	switch {
	case errors.As(err, &mountErr):
		return int(mountErr)
	case errors.Is(err, storage.ErrNativeMoveUnsupported):
		return -fuse.ENOTSUP
	case errors.Is(err, errEditDirectory):
		return -fuse.EISDIR
	case errors.Is(err, fs.ErrExist):
		return -fuse.EEXIST
	case err == nil:
		return 0
	case diskFull(err):
		return -fuse.ENOSPC
	case errors.Is(err, errWritePending):
		return -fuse.EBUSY
	case errors.Is(err, fs.ErrPermission):
		return -fuse.EACCES
	case errors.Is(err, fs.ErrNotExist):
		return -fuse.ENOENT
	case runtime.GOOS != "windows" && errors.Is(err, storage.ErrFileChanged):
		return -int(syscall.ESTALE)
	default:
		log.Printf("FreeSync drive: %v", err)
		return -fuse.EIO
	}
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

func (j writeJob) object() storage.Object {
	return storage.Object{Symlink: j.Symlink, Key: j.Key, Size: j.Size, LastModified: j.Modified}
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

func (job writeJob) entry() service.DriveEntry {
	return service.DriveEntry{Name: path.Base(job.Key), File: job.object(), Directory: job.Directory}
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
	return f.lookupEntry(ctx, name, f.store.ReadDir)
}

func (f *filesystem) lookupEntry(ctx context.Context, name string, list func(context.Context, string) ([]service.DriveEntry, error)) (service.DriveEntry, error) {
	if name == "/" {
		return service.DriveEntry{Directory: true}, nil
	}
	key := strings.TrimPrefix(name, "/")
	if visibleName(path.Base(name)) && f.writable() {
		if entry, handled := f.localEntry(key); handled {
			if entry.Name == "" {
				return service.DriveEntry{}, fs.ErrNotExist
			}
			return entry, nil
		}
	}
	dir := strings.TrimPrefix(path.Dir(name), "/")
	if f.pendingDirectory(dir) {
		return service.DriveEntry{}, fs.ErrNotExist
	}
	entries, err := list(ctx, dir)
	if err != nil {
		return service.DriveEntry{}, err
	}
	for _, entry := range entries {
		if entry.Name == path.Base(name) && visibleName(entry.Name) {
			return entry, nil
		}
	}
	return service.DriveEntry{}, fs.ErrNotExist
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
	f.setAttributes(stat, entry)
	f.applyMountAttributes(name, stat)
	return 0
}

func (f *filesystem) setAttributes(stat *fuse.Stat_t, entry service.DriveEntry) {
	if runtime.GOOS != "windows" {
		stat.Uid, stat.Gid = uint32(os.Getuid()), uint32(os.Getgid())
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
	stat.Mtim = fuse.NewTimespec(entry.File.LastModified)
}

func (f *filesystem) entries(ctx context.Context, dir string) ([]service.DriveEntry, error) {
	if !f.writable() {
		return f.readDirectory(ctx, dir)
	}
	var entries []service.DriveEntry
	var jobs []writeJob
	var pending bool
	if f.queue != nil {
		pending, jobs = f.queue.changes(dir)
	}
	if !pending {
		var err error
		entries, err = f.readDirectory(ctx, dir)
		if err != nil {
			return nil, err
		}
		if f.queue != nil {
			_, jobs = f.queue.changes(dir)
		}
	}
	merged := make(map[string]service.DriveEntry, len(entries))
	for _, entry := range entries {
		merged[entry.Name] = entry
	}
	for _, job := range jobs {
		if job.Source != "" && parentKey(job.Source) == dir {
			delete(merged, path.Base(job.Source))
		}
		if parentKey(job.Key) != dir {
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
	entries = make([]service.DriveEntry, 0, len(merged))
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
		if visibleName(entry.Name) && !fill(entry.Name, nil, 0) {
			break
		}
	}
	return 0
}

func (f *filesystem) Open(name string, flags int) (int, uint64) {
	if flags&(fuse.O_ACCMODE|fuse.O_TRUNC) != fuse.O_RDONLY {
		return f.openWritable(name, flags, false)
	}
	if f.cloud != nil {
		f.mutations.Lock()
		defer f.mutations.Unlock()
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
			return 0, f.addHandle(&openFile{info: storage.FileInfo{Object: job.object(), Revision: job.Revision}, local: local, delta: job.Delta})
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
		f.mutations.Lock()
		defer f.mutations.Unlock()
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
	}
	return f.next
}

func (f *filesystem) activeEdit(key string) *openFile {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.writers[key]
}

func (f *filesystem) Release(_ string, handle uint64) int {
	if file := f.handle(handle); file != nil && file.cloud != nil {
		return f.releaseCloudHandle(handle, file)
	}
	f.mutations.Lock()
	defer f.mutations.Unlock()
	return f.release(handle)
}
