package web

import "net/http"

// Routes serves the dashboard alongside the existing API.
func Routes(api http.Handler) http.Handler {
	mux := http.NewServeMux()
	if dashboard := assets(); dashboard != nil {
		mux.Handle("GET /{$}", dashboard)
		mux.Handle("GET /assets/", dashboard)
	}
	mux.Handle("/", api)
	return mux
}
