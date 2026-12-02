//go:build (darwin && macfuse && cgo) || (linux && fuse3 && cgo) || (windows && winfsp && !cgo)

package drive

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"runtime"
	"time"

	"github.com/devchux/freesync/internal/cache"
	"github.com/devchux/freesync/internal/storage"
	"github.com/winfsp/cgofuse/fuse"
)

func mount(ctx context.Context, store MountStorage, location, options, runtimeName string, writes *WriteConfig, cacheConfig cache.Config, ready func(string)) (err error) {
	files := &filesystem{store: store, open: make(map[uint64]*openFile), writers: make(map[string]*openFile)}
	if writes != nil && writes.Deferred == nil {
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
	directoryTTL := cacheConfig.MetadataTTL
	if writes != nil && directoryTTL <= 0 {
		directoryTTL = 2 * time.Second
	}
	directoryLimit := 64
	if writes != nil && writes.Deferred != nil {
		directoryTTL, directoryLimit = time.Duration(1<<63-1), 4096
	}
	files.directories = cache.New[string, *directoryIndex](directoryTTL, directoryLimit)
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
	files.commandCtx = lifetime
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
		if files.cloud == nil {
			queue, err := openWriteQueue(writes.SpoolDir, store, writes.Database)
			if err != nil {
				return err
			}
			if err := queue.setSpoolLimit(writes.SpoolLimit); err != nil {
				queue.close()
				return err
			}
			if err := queue.configureDeferred(writes.Deferred); err != nil {
				queue.close()
				return err
			}
			if writes.Deferred != nil {
				files.deferProject = writes.Deferred.Project
			}
			files.queue = queue
			queue.invalidate = files.invalidateWrite
			queue.committed = files.commitQueuedWrite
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
	var deferredResult chan error
	var deferredStarted chan struct{}
	var stopDeferred context.CancelFunc
	if writes != nil && writes.Deferred != nil {
		deferredResult = make(chan error, 1)
		deferredStarted = make(chan struct{})
		runCtx, cancelRun := context.WithCancel(ctx)
		stopDeferred = cancelRun
		defer cancelRun()
		files.onMount = func() {
			close(deferredStarted)
			if ready != nil {
				ready(location)
			}
			commandFinished := make(chan struct{})
			go func() {
				deferredResult <- files.runDeferred(runCtx, location, writes.Deferred)
				close(commandFinished)
			}()
			go func() {
				select {
				case <-commandFinished:
				case <-runCtx.Done():
					if ctx.Err() == nil {
						return
					}
				}
				host.Unmount()
			}()
		}
	} else if ready != nil {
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
	mounted := host.Mount(location, []string{"-o", options})
	if deferredResult != nil {
		stopDeferred()
		select {
		case <-deferredStarted:
			result := <-deferredResult
			if result != nil || mounted {
				return result
			}
		default:
		}
	}
	if !mounted {
		return fmt.Errorf("could not mount FreeSync at %s", location)
	}
	return nil
}
