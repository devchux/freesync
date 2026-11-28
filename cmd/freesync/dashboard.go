package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/devchux/freesync/internal/drive"
	localhttp "github.com/devchux/freesync/internal/http"
	"github.com/devchux/freesync/web"
)

func runDashboard(args []string) error {
	flags := flag.NewFlagSet("ui", flag.ContinueOnError)
	port := flags.Int("port", 8385, "local dashboard port")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 || *port < 0 || *port > 65535 {
		return errors.New("ui accepts only --port (0–65535)")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	storage := &dashboardStorage{ctx: ctx, status: dashboardMountStatus{State: "idle", Supported: drive.MountSupported}}
	api := http.NewServeMux()
	api.HandleFunc("GET /api/dashboard/provider", dashboardProvider)
	api.HandleFunc("POST /api/dashboard/test", storage.setup)
	api.HandleFunc("POST /api/dashboard/mount", storage.setup)
	api.HandleFunc("GET /api/dashboard/mount", storage.mountStatus)
	api.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			http.Error(w, "Dashboard unavailable. Build Freesync with make build.", http.StatusServiceUnavailable)
			return
		}
		http.NotFound(w, r)
	})
	server, err := localhttp.Listen(*port, web.Routes(web.DirectStorage, api))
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
	path, err := settingsPath()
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
