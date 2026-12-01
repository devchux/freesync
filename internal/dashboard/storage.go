package dashboard

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"mime"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/aws/smithy-go"
	"github.com/devchux/freesync/internal/cache"
	"github.com/devchux/freesync/internal/config"
	"github.com/devchux/freesync/internal/drive"
	"github.com/devchux/freesync/internal/httpapi"
	"github.com/devchux/freesync/internal/service"
)

type dashboardMountStatus struct {
	ConnectionID string `json:"connectionId,omitempty"`
	State        string `json:"state"`
	Location     string `json:"location,omitempty"`
	Writable     bool   `json:"writable"`
	Supported    bool   `json:"supported"`
	Platform     string `json:"platform"`
}

type dashboardStorage struct {
	fileMutations sync.Mutex
	transfers     map[string]fileTransfer
	ctx           context.Context
	dir           string
	mountDrive    func(context.Context, drive.MountStorage, *drive.WriteConfig, cache.Config, func(string)) error
	mu            sync.Mutex
	status        dashboardMountStatus
	done          chan struct{}
	cancelMount   context.CancelFunc
	pending       pendingMount
}

func dashboardJSON(w http.ResponseWriter, status int, value any) {
	_ = httpapi.WriteLocalJSON(w, status, value)
}

func (d *dashboardStorage) mountStatus(w http.ResponseWriter, _ *http.Request) {
	d.mu.Lock()
	defer d.mu.Unlock()
	status := d.status
	status.Platform = runtime.GOOS
	dashboardJSON(w, http.StatusOK, status)
}

type setupAction uint8

const (
	testConnection setupAction = iota
	saveConnection
	mountConnection
)

func (d *dashboardStorage) test(w http.ResponseWriter, r *http.Request) {
	d.setup(w, r, testConnection)
}

func (d *dashboardStorage) save(w http.ResponseWriter, r *http.Request) {
	d.setup(w, r, saveConnection)
}

func (d *dashboardStorage) mount(w http.ResponseWriter, r *http.Request) {
	d.setup(w, r, mountConnection)
}

func (d *dashboardStorage) setup(w http.ResponseWriter, r *http.Request, action setupAction) {
	if !localMutation(w, r) {
		return
	}
	var input struct {
		Name         string                 `json:"name"`
		ConnectionID string                 `json:"connectionId"`
		Settings     config.StorageSettings `json:"settings"`
		Passphrase   string                 `json:"passphrase"`
		Writable     bool                   `json:"writable"`
	}
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	decoder.DisallowUnknownFields()
	if mediaType != "application/json" || decoder.Decode(&input) != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	mount := action == mountConnection
	save := action == saveConnection
	if save {
		input.Name = strings.TrimSpace(input.Name)
		if input.Name == "" || len([]rune(input.Name)) > 80 || strings.EqualFold(input.Name, "Default connection") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
	}
	if input.Settings.S3.CredentialRef != "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if input.ConnectionID != "" {
		if !mount {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		saved, err := readDashboardConnection(d.dir, input.ConnectionID)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				w.WriteHeader(http.StatusNotFound)
			} else {
				w.WriteHeader(http.StatusInternalServerError)
			}
			return
		}
		input.Settings = saved.Settings
	}
	passphrase := []byte(input.Passphrase)
	defer clear(passphrase)
	cfg, err := prepareDashboardStorage(input.Settings, passphrase)
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	var mountCtx context.Context
	if mount {
		if d.mountDrive == nil {
			w.WriteHeader(http.StatusNotImplemented)
			return
		}
		mountCtx = d.reserveMount(input.ConnectionID)
		if mountCtx == nil {
			w.WriteHeader(http.StatusConflict)
			return
		}
	}
	handedOff := false
	defer func() {
		if mount && !handedOff {
			d.finishMount("idle")
		}
	}()

	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if mountCtx != nil {
		detach := context.AfterFunc(mountCtx, cancel)
		defer detach()
	}
	store, err := service.NewStorage(ctx, cfg.StorageConfig)
	if err == nil {
		_, err = store.ReadDir(ctx, "")
	}
	if ctx.Err() != nil {
		w.WriteHeader(http.StatusRequestTimeout)
		return
	}
	if err != nil {
		if cfg.Provider == service.StorageS3 {
			dashboardJSON(w, http.StatusUnprocessableEntity, map[string]string{"message": s3ConnectionMessage(err)})
		} else {
			w.WriteHeader(http.StatusUnprocessableEntity)
		}
		return
	}
	if save {
		err := cfg.SaveWithStorageCredentials(func(saved config.StorageSettings) error {
			return saveDashboardConnection(d.dir, savedDashboardConnection{input.Name, saved})
		})
		if errors.Is(err, os.ErrExist) {
			w.WriteHeader(http.StatusConflict)
		} else if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
		} else {
			w.WriteHeader(http.StatusCreated)
		}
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

	path := filepath.Join(d.dir, "settings.json")
	configDir := d.dir
	var writes *drive.WriteConfig
	if input.Writable {
		db, err := config.MountDatabaseConfig(path)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		writes = &drive.WriteConfig{SpoolDir: config.StorageQueuePath(configDir, cfg.StorageConfig), Database: db}
	}
	if ctx.Err() != nil || mountCtx.Err() != nil {
		w.WriteHeader(http.StatusRequestTimeout)
		return
	}
	if input.ConnectionID == "" {
		if err := cfg.SaveWithStorageCredentials(func(saved config.StorageSettings) error {
			return config.WriteSettings(filepath.Join(configDir, "storage.json"), saved)
		}); err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
	}
	d.mu.Lock()
	err = mountCtx.Err()
	if err == nil {
		err = config.WriteSettings(filepath.Join(d.dir, "mount.json"), directMountPreference{
			ConnectionID: input.ConnectionID, Writable: input.Writable,
		})
	}
	d.mu.Unlock()
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	handedOff = true
	d.launchMount(mountCtx, store, writes, input.ConnectionID, config.StorageCachePath(configDir, cfg.StorageConfig))
	w.WriteHeader(http.StatusAccepted)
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
		err := d.mountDrive(ctx, store, writes, cache.Config{DiskPath: cachePath, DataTTL: 30 * time.Second, MetadataTTL: 5 * time.Second}, func(location string) {
			d.mu.Lock()
			defer d.mu.Unlock()
			if d.status.State == "starting" {
				d.status = dashboardMountStatus{State: "mounted", ConnectionID: id, Location: location, Writable: writes != nil, Supported: true}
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
	d.status = dashboardMountStatus{State: state, Supported: d.mountDrive != nil}
	close(d.done)
	d.done = nil
}

func prepareDashboardStorage(cfg config.StorageSettings, passphrase []byte) (config.StorageSettings, error) {
	if err := cfg.LoadS3Credentials(); err != nil {
		return cfg, err
	}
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
	cfg.PrivateKeyFile, err = config.LocalStoragePath(cfg.PrivateKeyFile)
	if err != nil {
		return cfg, err
	}
	cfg.SFTP.KnownHostsFile, err = config.LocalStoragePath(cfg.SFTP.KnownHostsFile)
	if err != nil {
		return cfg, err
	}
	return config.LoadStorageSignerWithPassphrase(cfg, passphrase, false)
}

func s3ConnectionMessage(err error) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return "The S3 endpoint timed out. Check the endpoint URL and network connection."
	}
	var apiError smithy.APIError
	if errors.As(err, &apiError) {
		switch apiError.ErrorCode() {
		case "NoSuchBucket", "NotFound":
			return "The S3 provider couldn’t find the bucket. Check the bucket name and endpoint."
		case "AccessDenied", "Forbidden":
			return "The S3 provider denied access. Check that the access key has permission to list this bucket."
		case "InvalidAccessKeyId", "InvalidToken", "ExpiredToken":
			return "The S3 provider rejected the credentials. Check the access key ID and any session token."
		case "SignatureDoesNotMatch", "AuthorizationHeaderMalformed":
			return "The S3 provider rejected the request signature. Check the secret access key, signing region, and endpoint."
		case "PermanentRedirect", "IncorrectEndpoint":
			return "The S3 provider expects a different endpoint. Check the endpoint and signing region for this bucket."
		}
	}
	var networkError net.Error
	if errors.As(err, &networkError) {
		return "FreeSync couldn’t reach the S3 endpoint. Check the URL and network connection."
	}
	return "Couldn’t list the S3 bucket. Check the endpoint, bucket name, signing region, and access keys."
}
