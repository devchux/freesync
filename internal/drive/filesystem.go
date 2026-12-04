//go:build (darwin && macfuse && cgo) || (linux && fuse3 && cgo) || (windows && winfsp && !cgo)

package drive

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"runtime"
	"sync"
	"sync/atomic"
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
	store           driveReader
	directories     *cache.Cache[string, *directoryIndex]
	metadata        *cache.Cache[string, storage.FileInfo]
	reader          *cache.Reader
	disk            *cache.Disk
	metadataTTL     time.Duration
	catalogMu       sync.Mutex
	catalogEpoch    uint64
	mu              sync.Mutex
	next            uint64
	open            map[uint64]*openFile
	queue           *writeQueue
	cloud           cloudWriteRemote
	smallFiles      smallCloudRemote
	directFiles     bufferedDirectRemote
	cloudBuffers    chan struct{}
	cloudUploads    chan struct{}
	pathMu          sync.Mutex
	reserved        map[string]chan struct{}
	attributeMu     sync.RWMutex
	attributes      map[string]mountAttributes
	writers         map[string]*openFile
	stopWrites      func()
	stopCheckpoints func()
	onMount         func()
	finderTrash     bool
	directDeletes   bool
	commandCtx      context.Context
	listCalls       atomic.Uint64
	listErrors      atomic.Uint64
	listNanos       atomic.Uint64
	writeErrors     map[string]error
	writerEpoch     uint64
	deferProject    string
	autoPublish     bool
	reportSync      func(string)
}

func (f *filesystem) Init() {
	if f.finderTrash {
		f.prepareFinderTrash()
	}
	if f.onMount != nil {
		defer f.onMount()
	} else if f.directories != nil {
		if f.autoPublish {
			fmt.Fprintln(os.Stderr, "FreeSync is syncing changes automatically. Mount commands: refresh, status, wait-sync.")
		} else if f.deferProject == "." {
			fmt.Fprintln(os.Stderr, "FreeSync is staging changes locally. Mount commands: refresh, status, publish.")
			f.watchMountBatch()
		} else {
			fmt.Fprintln(os.Stderr, "Mount commands: refresh, status, wait-sync.")
		}
		go f.readMountCommands()
	}
	if f.autoPublish || f.reportSync != nil {
		go f.monitorSync()
	}
	if f.queue == nil {
		return
	}
	checkpointsDone := make(chan struct{})
	f.stopCheckpoints = func() { <-checkpointsDone }
	go func() {
		defer close(checkpointsDone)
		f.checkpointWriters()
	}()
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
	if b := f.queue.budget; b != nil {
		b.mu.Lock()
		total = min(total, uint64(b.limit))
		available = min(available, uint64(max(0, b.limit-b.used)))
		b.mu.Unlock()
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
