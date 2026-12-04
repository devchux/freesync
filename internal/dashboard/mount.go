package dashboard

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/devchux/freesync/internal/cache"
	"github.com/devchux/freesync/internal/config"
	"github.com/devchux/freesync/internal/drive"
	"github.com/devchux/freesync/internal/service"
)

type mountState struct {
	mountDrive  func(context.Context, drive.MountStorage, *drive.WriteConfig, cache.Config, func(string)) error
	mu          sync.Mutex
	status      dashboardMountStatus
	done        chan struct{}
	cancelMount context.CancelFunc
	pending     pendingMount
	operations  *drive.Operations
}

type dashboardMountStatus struct {
	ConnectionID string `json:"connectionId,omitempty"`
	State        string `json:"state"`
	Location     string `json:"location,omitempty"`
	Writable     bool   `json:"writable"`
	Supported    bool   `json:"supported"`
	Sync         string `json:"sync,omitempty"`
	Platform     string `json:"platform"`
}

func (d *dashboardStorage) mountStatus(w http.ResponseWriter, _ *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	status := d.status
	status.Platform = runtime.GOOS
	dashboardJSON(w, http.StatusOK, status)
}

func (d *dashboardStorage) reserveMount(id string) context.Context {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.reserveMountLocked(id)
}

func (d *dashboardStorage) reserveMountLocked(id string) context.Context {
	if d.done != nil {
		return nil
	}
	ctx, cancel := context.WithCancel(d.ctx)
	d.cancelMount = cancel
	d.done = make(chan struct{})
	d.status = dashboardMountStatus{State: "starting", Supported: true, ConnectionID: id}
	return ctx
}

func (d *dashboardStorage) stopMount(w http.ResponseWriter, r *http.Request) {
	if !localMutation(w, r) {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := os.Remove(filepath.Join(d.dir, "mount.json")); err != nil && !errors.Is(err, os.ErrNotExist) {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if d.cancelMount == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	d.status.State = "stopping"
	d.cancelMount()
	w.WriteHeader(http.StatusAccepted)
}

func (d *dashboardStorage) launchMount(ctx context.Context, store drive.MountStorage, writes *drive.WriteConfig, id, cachePath string) {
	go func() {
		if ctx.Err() != nil {
			d.finishMount("idle")
			return
		}
		if writes != nil {
			writes.OperationsReady = func(manager *drive.Operations) {
				d.mu.Lock()
				defer d.mu.Unlock()
				if ctx.Err() == nil && d.status.State == "starting" {
					d.operations = manager
				}
			}
			writes.SyncStatus = func(state string) {
				d.mu.Lock()
				defer d.mu.Unlock()
				if ctx.Err() == nil && (d.status.State == "starting" || d.status.State == "mounted") {
					d.status.Sync = state
				}
			}
		}
		err := d.mountDrive(ctx, store, writes, cache.Config{DiskPath: cachePath, DataTTL: 30 * time.Second, MetadataTTL: 5 * time.Second}, func(location string) {
			d.mu.Lock()
			defer d.mu.Unlock()
			if d.status.State == "starting" {
				d.status = dashboardMountStatus{State: "mounted", ConnectionID: id, Location: location, Writable: writes != nil, Supported: true, Sync: d.status.Sync}
			}
		})
		if err != nil && !errors.Is(err, context.Canceled) {
			log.Printf("Dashboard mount: %v", err)
			d.finishMount("error")
			return
		}
		d.finishMount("idle")
	}()
}

func (d *dashboardStorage) finishMount(state string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.cancelMount()
	d.cancelMount = nil
	d.operations = nil
	d.status = dashboardMountStatus{State: state, Supported: d.mountDrive != nil}
	close(d.done)
	d.done = nil
}

func (d *dashboardStorage) directMountWrites(cfg service.StorageConfig, writable bool) (*drive.WriteConfig, error) {
	return d.writableMountConfig(config.StorageQueuePath(d.dir, cfg), writable)
}

func (d *dashboardStorage) writableMountConfig(spool string, writable bool) (*drive.WriteConfig, error) {
	if !writable {
		return nil, nil
	}
	db, err := config.MountDatabaseConfig(filepath.Join(d.dir, "settings.json"))
	if err != nil {
		return nil, err
	}
	return &drive.WriteConfig{SpoolDir: spool, Database: db, Deferred: &drive.DeferredRun{Automatic: true}}, nil
}
