package dashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/devchux/freesync/internal/config"
	"github.com/devchux/freesync/internal/drive"
	"github.com/devchux/freesync/internal/httpapi"
	"github.com/devchux/freesync/internal/route"
)

func Run(port int) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	path, err := config.SettingsPath()
	if err != nil {
		return err
	}
	storage, host := localServices(ctx, filepath.Dir(path))
	defer func() { stop(); host.wait() }()
	api := localRoutes(storage, host)
	server, err := httpapi.Listen(port, route.Dashboard(route.DirectStorage, api))
	if err != nil {
		return err
	}

	mountResume := make(chan struct{})
	go func() {
		defer close(mountResume)
		storage.resumeDirectMount()
	}()
	defer func() { stop(); <-mountResume }()
	resume := make(chan struct{})
	go func() {
		defer close(resume)
		host.resume()
	}()
	defer func() { stop(); <-resume }()

	done := make(chan error, 1)
	go func() { done <- server.Serve() }()
	fmt.Printf("Freesync dashboard at http://%s\n", server.Addr())

	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		err := server.Shutdown()
		storage.mu.Lock()
		mountDone := storage.done
		storage.mu.Unlock()
		if mountDone != nil {
			<-mountDone
		}
		return err
	}
}

func localServices(ctx context.Context, dir string) (*dashboardStorage, *localHost) {
	storage := &dashboardStorage{ctx: ctx, dir: dir, mountState: mountState{status: dashboardMountStatus{State: "idle", Supported: drive.MountSupported}}}
	if drive.MountSupported {
		storage.mountDrive = drive.MountWithContext
	}
	host := &localHost{ctx: ctx, dir: dir, status: hostStatus{State: "idle"}}
	return storage, host
}

func localRoutes(storage *dashboardStorage, host *localHost) http.Handler {
	api := route.Direct(route.DirectHandlers{
		Provider:       storage.provider,
		Connections:    storage.connections,
		Save:           storage.save,
		Test:           storage.test,
		Mount:          storage.mount,
		MountStatus:    storage.mountStatus,
		Browse:         storage.browse,
		PreviewFile:    storage.previewFile,
		UploadFile:     storage.uploadFile,
		CreateFolder:   storage.createFolder,
		DeleteEntry:    storage.deleteEntry,
		CreateTransfer: storage.createTransfer,
		ServeTransfer:  storage.serveTransfer,
	})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/direct/catalog", storage.catalog)
	mux.HandleFunc("POST /api/direct/files/restore-trash", storage.restoreTrash)
	mux.HandleFunc("POST /api/direct/connections/{connection}/inventory", storage.connectionInventory)
	mux.HandleFunc("GET /api/local/activity", storage.activity)
	mux.HandleFunc("GET /api/local/activity/drafts/{id}", storage.downloadRecoveredDraft)
	mux.HandleFunc("POST /api/local/activity", storage.startActivity)
	mux.HandleFunc("POST /api/local/activity/{id}/{action}", storage.changeActivity)
	mux.Handle("/", api)
	return route.Local(mux, route.LocalHandlers{
		HostStatus: host.snapshot, StartHost: host.start, StopHost: host.stop,
		Backup: host.backup, Restore: host.restore, BackupToken: host.downloadBackupToken, MountStatus: storage.mountStatus, MountManaged: storage.mountManaged, StopMount: storage.stopMount,
		AuthorizeMount: storage.authorizeMount, CompleteMount: storage.completeMount,
	})
}

// provider exposes only the provider name, never the connection settings.
func (d *dashboardStorage) provider(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	var result struct {
		Provider string `json:"provider"`
	}
	data, err := os.ReadFile(filepath.Join(d.dir, "storage.json"))
	if !errors.Is(err, os.ErrNotExist) {
		if err != nil || json.Unmarshal(data, &result) != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}
