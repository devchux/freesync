package dashboard

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/devchux/freesync/internal/config"
	"github.com/devchux/freesync/internal/drive"
	"github.com/devchux/freesync/internal/service"
)

type directMountPreference struct {
	ConnectionID string
	Writable     bool
}

func (d *dashboardStorage) resumeDirectMount() {
	if d.mountDrive == nil {
		return
	}
	// Reserve under the same lock used by an explicit stop so a stale
	// preference cannot restart a mount after the user has stopped it.
	d.mu.Lock()
	data, err := os.ReadFile(filepath.Join(d.dir, "mount.json"))
	if err != nil {
		d.mu.Unlock()
		if !errors.Is(err, os.ErrNotExist) {
			log.Printf("Read saved mount: %v", err)
		}
		return
	}
	var preference directMountPreference
	if err := json.Unmarshal(data, &preference); err != nil {
		d.mu.Unlock()
		log.Printf("Read saved mount: %v", err)
		return
	}
	mountCtx := d.reserveMountLocked(preference.ConnectionID)
	d.mu.Unlock()
	if mountCtx == nil {
		return
	}
	if err := d.restoreDirectMount(mountCtx, preference); err != nil {
		log.Printf("Restore saved mount: %v", err)
		d.finishMount("error")
	}
}

func (d *dashboardStorage) restoreDirectMount(mountCtx context.Context, preference directMountPreference) error {
	cfg, err := savedStorage(d.dir, preference.ConnectionID, "")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(mountCtx, 20*time.Second)
	defer cancel()
	store, err := service.NewStorage(ctx, cfg.StorageConfig)
	if err != nil {
		return err
	}
	var writes *drive.WriteConfig
	if preference.Writable {
		if !store.WritableMount() {
			return errors.New("saved connection does not support writable mounts")
		}
		db, err := config.MountDatabaseConfig(filepath.Join(d.dir, "settings.json"))
		if err != nil {
			return err
		}
		writes = &drive.WriteConfig{SpoolDir: config.StorageQueuePath(d.dir, cfg.StorageConfig), Database: db}
	}
	d.launchMount(mountCtx, store, writes, preference.ConnectionID, config.StorageCachePath(d.dir, cfg.StorageConfig))
	return nil
}
