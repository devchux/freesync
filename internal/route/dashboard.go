package route

import (
	"encoding/json"
	"net/http"

	"github.com/devchux/freesync/web"
)

type Mode string

const (
	DirectStorage Mode = "direct"
	ManagedDrives Mode = "managed"
)

// Dashboard serves the dashboard alongside the existing API.
func Dashboard(mode Mode, api http.Handler) http.Handler {
	mux := http.NewServeMux()
	if dashboard := web.Assets(); dashboard != nil {
		mux.HandleFunc("GET /api/dashboard/mode", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			_ = json.NewEncoder(w).Encode(struct {
				Mode Mode `json:"mode"`
			}{Mode: mode})
		})
		mux.Handle("GET /{$}", dashboard)
		paths := []string{"/login", "/signup", "/authorize", "/invite/{drive}"}
		if mode == DirectStorage {
			paths = []string{"/welcome", "/server", "/setup", "/connections", "/connections/new", "/connections/{connection}/files", "/settings", "/settings/sharing", "/settings/restore-backup", "/settings/open-server", "/settings/mount-drive", "/host"}
		}
		paths = append(paths, "/files", "/activity", "/trash")
		if mode == ManagedDrives {
			paths = append(paths, "/settings")
		}
		for _, path := range paths {
			mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
				entry := r.Clone(r.Context())
				entry.URL.Path = "/"
				entry.URL.RawPath = ""
				dashboard.ServeHTTP(w, entry)
			})
		}
		mux.Handle("GET /assets/", dashboard)
	}
	mux.Handle("/", api)
	return mux
}
