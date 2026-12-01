package dashboard

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/devchux/freesync/internal/config"
	"github.com/devchux/freesync/internal/database"
	"github.com/devchux/freesync/internal/hosting"
	"github.com/devchux/freesync/internal/managed"
	"github.com/devchux/freesync/internal/service"
)

type hostSettings struct {
	ConnectionID string          `json:"connectionId"`
	Passphrase   string          `json:"passphrase"`
	Database     database.Config `json:"database"`
	Port         int             `json:"port"`
	PublicURL    string          `json:"publicUrl"`
}

type hostStatus struct {
	State     string        `json:"state"`
	LocalURL  string        `json:"localUrl,omitempty"`
	PublicURL string        `json:"publicUrl,omitempty"`
	Error     string        `json:"error,omitempty"`
	Setup     *hostSettings `json:"setup,omitempty"`
}

type savedHost struct {
	Enabled  bool         `json:"enabled"`
	Settings hostSettings `json:"settings"`
}

type localHost struct {
	ctx    context.Context
	dir    string
	mu     sync.Mutex
	status hostStatus
	server *hosting.Server
	cancel context.CancelFunc
	done   chan struct{}
	saved  *savedHost
}

func (h *localHost) snapshot(w http.ResponseWriter, _ *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	status := h.status
	if h.saved != nil {
		setup := h.saved.Settings
		setup.Passphrase = ""
		if setup.Database.Type != database.SQLite {
			setup.Database.Address = ""
		}
		status.Setup = &setup
	}
	dashboardJSON(w, http.StatusOK, status)
}

func (h *localHost) begin(state string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.done != nil {
		return false
	}
	h.done = make(chan struct{})
	h.status = hostStatus{State: state}
	return true
}

func (h *localHost) finish(status hostStatus) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.server, h.cancel = nil, nil
	h.status = status
	close(h.done)
	h.done = nil
}

func (s *hostSettings) configureDatabase(dir string, restoring bool) error {
	kind, err := database.ParseType(s.Database.Type)
	if err != nil {
		return err
	}
	s.Database.Type = kind
	if s.Database.Address == "" {
		if restoring || kind != database.SQLite {
			return errors.New("provide a database destination")
		}
		s.Database.Address = filepath.Join(dir, "managed.sqlite")
	}
	return nil
}

func (s *hostSettings) storage(ctx context.Context, dir string) (*service.Storage, error) {
	cfg, err := savedStorage(dir, s.ConnectionID, s.Passphrase)
	if err != nil {
		return nil, err
	}
	return service.NewStorage(ctx, cfg.StorageConfig)
}

func (h *localHost) start(w http.ResponseWriter, r *http.Request) {
	var settings hostSettings
	if !localJSON(w, r, &settings) {
		return
	}
	if settings.Port < 0 || settings.Port > 65535 {
		http.Error(w, "Enter a valid port", http.StatusBadRequest)
		return
	}
	if settings.PublicURL != "" {
		u, err := url.Parse(settings.PublicURL)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
			(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
			http.Error(w, "Enter an HTTPS origin for your reverse proxy", http.StatusBadRequest)
			return
		}
		settings.PublicURL = strings.TrimRight(u.String(), "/")
	}
	h.mu.Lock()
	if settings.Database.Address == "" && h.saved != nil && settings.Database.Type == h.saved.Settings.Database.Type {
		settings.Database.Address = h.saved.Settings.Database.Address
	}
	h.mu.Unlock()
	if err := settings.configureDatabase(h.dir, false); err != nil {
		http.Error(w, "Check the database type and enter a connection string if required.", http.StatusBadRequest)
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(65 * time.Second))
	if failure := h.enable(r.Context(), settings, true); failure != nil {
		http.Error(w, failure.message, failure.status)
		return
	}
	h.mu.Lock()
	state := h.status
	h.mu.Unlock()
	dashboardJSON(w, http.StatusAccepted, state)
}

type hostFailure struct {
	status  int
	message string
}

func (h *localHost) settingsPath() string {
	return filepath.Join(h.dir, "sharing.json")
}

func (h *localHost) resume() {
	data, err := os.ReadFile(h.settingsPath())
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	var saved savedHost
	if err != nil || json.Unmarshal(data, &saved) != nil {
		h.mu.Lock()
		if h.done == nil {
			h.status = hostStatus{State: "error", Error: "Couldn’t read saved sharing settings. Review the settings and enable sharing again."}
		}
		h.mu.Unlock()
		return
	}
	h.mu.Lock()
	if h.saved != nil || h.done != nil {
		h.mu.Unlock()
		return
	}
	h.saved = &saved
	if saved.Enabled {
		h.done = make(chan struct{})
		h.status = hostStatus{State: "starting"}
	}
	h.mu.Unlock()
	if saved.Enabled {
		h.enable(h.ctx, saved.Settings, false)
	}
}

func (h *localHost) enable(ctx context.Context, settings hostSettings, persist bool) (failure *hostFailure) {
	if persist && !h.begin("starting") {
		return &hostFailure{http.StatusConflict, "A host operation is already running"}
	}
	defer func() {
		if failure != nil {
			status := hostStatus{State: "idle"}
			if !persist {
				status = hostStatus{State: "error", Error: failure.message}
			}
			h.finish(status)
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	contents, err := settings.storage(ctx, h.dir)
	if err == nil {
		_, err = contents.ReadDir(ctx, "")
	}
	if err != nil {
		return &hostFailure{http.StatusUnprocessableEntity, "Couldn’t access storage. Check the storage connection and enter the SSH key passphrase if required."}
	}
	srv, err := hosting.Open(ctx, net.JoinHostPort("127.0.0.1", strconv.Itoa(settings.Port)), settings.Database, contents)
	if errors.Is(err, hosting.ErrListen) {
		return &hostFailure{http.StatusUnprocessableEntity, "Couldn’t listen on the local port. Choose a different port and try again."}
	}
	if err != nil {
		return &hostFailure{http.StatusUnprocessableEntity, "Couldn’t open or initialize the database. Check its address and permissions."}
	}
	settings.Passphrase = ""
	saved := savedHost{Enabled: true, Settings: settings}
	if persist {
		if err := config.WriteSettings(h.settingsPath(), saved); err != nil {
			_ = srv.Close()
			return &hostFailure{http.StatusInternalServerError, "Couldn’t save sharing settings. Check the FreeSync settings directory permissions."}
		}
	}
	run, stop := context.WithCancel(h.ctx)
	state := hostStatus{State: "running", LocalURL: "http://" + srv.Addr(), PublicURL: settings.PublicURL}
	h.mu.Lock()
	h.server, h.cancel, h.status, h.saved = srv, stop, state, &saved
	h.mu.Unlock()
	go func() {
		defer stop()
		state := hostStatus{State: "idle"}
		if err := srv.Run(run); err != nil {
			state = hostStatus{State: "error", Error: "Sharing stopped unexpectedly. Review the settings and enable it again."}
		}
		h.finish(state)
	}()
	return nil
}

func (h *localHost) stop(w http.ResponseWriter, r *http.Request) {
	if !localMutation(w, r) {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.saved != nil && h.saved.Enabled {
		if h.status.State == "starting" {
			http.Error(w, "Wait for sharing to finish starting before disabling it.", http.StatusConflict)
			return
		}
		saved := *h.saved
		saved.Enabled = false
		if err := config.WriteSettings(h.settingsPath(), saved); err != nil {
			http.Error(w, "Couldn’t save sharing settings. Check the FreeSync settings directory permissions.", http.StatusInternalServerError)
			return
		}
		h.saved = &saved
	}
	if h.status.State == "running" {
		h.status.State = "stopping"
		h.cancel()
	}
	w.WriteHeader(http.StatusAccepted)
}

func (h *localHost) wait() {
	h.mu.Lock()
	done := h.done
	h.mu.Unlock()
	if done != nil {
		<-done
	}
}

func (h *localHost) downloadBackupToken(w http.ResponseWriter, r *http.Request) {
	if !localMutation(w, r) {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.status.State != "running" {
		http.Error(w, "Start the local server before generating a backup token", http.StatusConflict)
		return
	}
	token, err := managed.RotateBackupToken(r.Context(), h.server.API.DB, h.server.API.DatabaseType)
	if err != nil {
		http.Error(w, "Couldn’t generate a backup token", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="freesync-backup-token.txt"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = io.WriteString(w, token+"\n")
}

func (h *localHost) backup(w http.ResponseWriter, r *http.Request) {
	if !localMutation(w, r) {
		return
	}
	h.mu.Lock()
	if h.status.State != "running" {
		h.mu.Unlock()
		http.Error(w, "Start the local server before backing it up", http.StatusConflict)
		return
	}
	// Hold the lifecycle lock so shutdown cannot close the database during a backup.
	defer h.mu.Unlock()
	_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
	w.Header().Set("Content-Disposition", `attachment; filename="freesync-backup.tar"`)
	w.Header().Set("Cache-Control", "no-store")
	if err := h.server.API.Backup(w, r.Context()); err != nil {
		w.Header().Del("Content-Disposition")
		http.Error(w, "Couldn’t create the backup", http.StatusBadGateway)
	}
}

func (h *localHost) restore(w http.ResponseWriter, r *http.Request) {
	if !localMutation(w, r) {
		return
	}
	if !h.begin("restoring") {
		http.Error(w, "Stop the local server before restoring", http.StatusConflict)
		return
	}
	defer h.finish(hostStatus{State: "idle"})
	_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
	reader, err := r.MultipartReader()
	if err != nil {
		http.Error(w, "Choose a backup archive", http.StatusBadRequest)
		return
	}
	part, err := reader.NextPart()
	if err != nil || part.FormName() != "settings" {
		http.Error(w, "Provide restore settings before the archive", http.StatusBadRequest)
		return
	}
	var settings hostSettings
	decoder := json.NewDecoder(io.LimitReader(part, 32<<10))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&settings) != nil || decoder.Decode(new(any)) != io.EOF {
		http.Error(w, "Invalid restore settings", http.StatusBadRequest)
		return
	}
	part, err = reader.NextPart()
	if err != nil || part.FormName() != "archive" || part.FileName() == "" {
		http.Error(w, "Choose a backup archive", http.StatusBadRequest)
		return
	}
	if err := settings.configureDatabase(h.dir, true); err != nil {
		http.Error(w, "Couldn’t open the storage or database settings", http.StatusUnprocessableEntity)
		return
	}
	contents, err := settings.storage(r.Context(), h.dir)
	if err != nil {
		http.Error(w, "Couldn’t open the storage or database settings", http.StatusUnprocessableEntity)
		return
	}
	if err := managed.RestoreIntoEmptyStorage(r.Context(), settings.Database, contents, part); err != nil {
		http.Error(w, "Restore failed. Check the archive and choose empty storage and a database with no managed accounts or drives", http.StatusUnprocessableEntity)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
