package web

import (
	"encoding/json"
	"net/http"
)

type Mode string

const (
	DirectStorage Mode = "direct"
	ManagedDrives Mode = "managed"
)

// Routes serves the dashboard alongside the existing API.
func Routes(mode Mode, api http.Handler) http.Handler {
	mux := http.NewServeMux()
	if dashboard := assets(); dashboard != nil {
		mux.HandleFunc("GET /api/dashboard", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			_ = json.NewEncoder(w).Encode(struct {
				Mode Mode `json:"mode"`
			}{Mode: mode})
		})
		mux.Handle("GET /{$}", dashboard)
		mux.Handle("GET /assets/", dashboard)
	}
	mux.Handle("/", api)
	return mux
}
