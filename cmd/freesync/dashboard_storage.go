package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"mime"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/devchux/freesync/internal/cache"
	"github.com/devchux/freesync/internal/drive"
	"github.com/devchux/freesync/internal/service"
)

type dashboardMountStatus struct {
	State     string `json:"state"`
	Location  string `json:"location,omitempty"`
	Writable  bool   `json:"writable"`
	Supported bool   `json:"supported"`
}

type dashboardStorage struct {
	ctx    context.Context
	mu     sync.Mutex
	status dashboardMountStatus
	done   chan struct{}
}

func dashboardJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func (d *dashboardStorage) mountStatus(w http.ResponseWriter, _ *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	dashboardJSON(w, http.StatusOK, d.status)
}

func (d *dashboardStorage) setup(w http.ResponseWriter, r *http.Request) {
	// Restrict browser mutations to the dashboard's loopback origin.
	if r.Header.Get("Origin") != "http://"+r.Host {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	var input struct {
		Settings   storageSettings `json:"settings"`
		Passphrase string          `json:"passphrase"`
		Writable   bool            `json:"writable"`
	}
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	decoder.DisallowUnknownFields()
	if mediaType != "application/json" || decoder.Decode(&input) != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	passphrase := []byte(input.Passphrase)
	defer clear(passphrase)
	cfg, err := prepareDashboardStorage(input.Settings, passphrase)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	mount := r.URL.Path == "/api/dashboard/mount"
	if mount {
		if !drive.MountSupported {
			w.WriteHeader(http.StatusNotImplemented)
			return
		}
		d.mu.Lock()
		if d.done != nil {
			d.mu.Unlock()
			w.WriteHeader(http.StatusConflict)
			return
		}
		d.done = make(chan struct{})
		d.status = dashboardMountStatus{State: "starting", Supported: true}
		d.mu.Unlock()
	}
	handedOff := false
	defer func() {
		if mount && !handedOff {
			d.finishMount("idle")
		}
	}()

	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	store, err := service.NewStorage(ctx, cfg.StorageConfig)
	if err == nil {
		_, err = store.List(ctx, "")
	}
	if err != nil {
		w.WriteHeader(http.StatusUnprocessableEntity)
		return
	}
	if !mount {
		dashboardJSON(w, http.StatusOK, struct {
			Writable bool `json:"writable"`
		}{store.WritableMount()})
		return
	}
	if input.Writable && !store.WritableMount() {
		w.WriteHeader(http.StatusBadRequest)
		return
	}

	path, err := settingsPath()
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	configDir := filepath.Dir(path)
	var writes *drive.WriteConfig
	if input.Writable {
		db, err := mountDatabaseConfig(path)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		writes = &drive.WriteConfig{SpoolDir: storageQueuePath(configDir, cfg.StorageConfig), Database: db}
	}
	if err := ctx.Err(); err != nil {
		w.WriteHeader(http.StatusRequestTimeout)
		return
	}
	if err := writeSettings(filepath.Join(configDir, "storage.json"), cfg); err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	handedOff = true
	go func() {
		err := drive.MountWithContext(d.ctx, store, writes, cache.Config{}, func(location string) {
			d.mu.Lock()
			defer d.mu.Unlock()
			d.status = dashboardMountStatus{State: "mounted", Location: location, Writable: writes != nil, Supported: true}
		})
		if err != nil {
			log.Printf("Direct storage mount: %v", err)
			d.finishMount("error")
			return
		}
		d.finishMount("idle")
	}()
	w.WriteHeader(http.StatusAccepted)
}

func (d *dashboardStorage) finishMount(state string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.status = dashboardMountStatus{State: state, Supported: drive.MountSupported}
	close(d.done)
	d.done = nil
}

func prepareDashboardStorage(cfg storageSettings, passphrase []byte) (storageSettings, error) {
	if cfg.Provider != service.StorageSFTP {
		return cfg, nil
	}
	if strings.TrimSpace(cfg.PrivateKeyFile) == "" {
		return cfg, errors.New("SSH private key file is required")
	}
	if strings.TrimSpace(cfg.SFTP.KnownHostsFile) == "" {
		cfg.SFTP.KnownHostsFile = "~/.ssh/known_hosts"
	}
	var err error
	cfg.PrivateKeyFile, err = localStoragePath(cfg.PrivateKeyFile)
	if err != nil {
		return cfg, err
	}
	cfg.SFTP.KnownHostsFile, err = localStoragePath(cfg.SFTP.KnownHostsFile)
	if err != nil {
		return cfg, err
	}
	return loadStorageSignerWithPassphrase(cfg, passphrase, false)
}
