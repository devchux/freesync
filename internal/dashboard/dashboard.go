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
	localhttp "github.com/devchux/freesync/internal/http"
	"github.com/devchux/freesync/internal/route"
)

func Run(port int) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	storage := &dashboardStorage{ctx: ctx, status: dashboardMountStatus{State: "idle", Supported: drive.MountSupported}}
	api := route.Direct(dashboardProvider, storage.connections, storage.save, storage.test, storage.mount, storage.mountStatus)
	server, err := localhttp.Listen(port, route.Dashboard(route.DirectStorage, api))
	if err != nil {
		return err
	}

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

// dashboardProvider exposes only the provider name, never the connection settings.
func dashboardProvider(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	path, err := config.SettingsPath()
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	var result struct {
		Provider string `json:"provider"`
	}
	data, err := os.ReadFile(filepath.Join(filepath.Dir(path), "storage.json"))
	if !errors.Is(err, os.ErrNotExist) {
		if err != nil || json.Unmarshal(data, &result) != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}
