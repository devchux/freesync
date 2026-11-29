package route

import "net/http"

// Direct registers storage setup and mount endpoints for the local dashboard.
func Direct(provider, connections, save, test, mount, mountStatus, browse, previewFile, uploadFile, createFolder, deleteEntry, createTransfer, serveTransfer http.HandlerFunc) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/direct/provider", provider)
	mux.HandleFunc("GET /api/direct/connections", connections)
	mux.HandleFunc("POST /api/direct/connections", save)
	mux.HandleFunc("POST /api/direct/connections/test", test)
	mux.HandleFunc("POST /api/direct/mount", mount)
	mux.HandleFunc("GET /api/direct/mount", mountStatus)
	mux.HandleFunc("POST /api/direct/browse", browse)
	mux.HandleFunc("POST /api/direct/files/preview", previewFile)
	mux.HandleFunc("POST /api/direct/files", uploadFile)
	mux.HandleFunc("POST /api/direct/folders", createFolder)
	mux.HandleFunc("DELETE /api/direct/files", deleteEntry)
	mux.HandleFunc("POST /api/direct/files/transfer", createTransfer)
	mux.HandleFunc("GET /api/direct/files/transfer/{token}", serveTransfer)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			http.Error(w, "Dashboard unavailable. Build Freesync with make build.", http.StatusServiceUnavailable)
			return
		}
		http.NotFound(w, r)
	})
	return mux
}
