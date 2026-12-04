package route

import "net/http"

type DirectHandlers struct {
	Provider, Connections, Save, Test, Mount, MountStatus, Browse                     http.HandlerFunc
	PreviewFile, UploadFile, CreateFolder, DeleteEntry, CreateTransfer, ServeTransfer http.HandlerFunc
}

// Direct registers storage setup and mount endpoints for the local dashboard.
func Direct(h DirectHandlers) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/direct/provider", h.Provider)
	mux.HandleFunc("GET /api/direct/connections", h.Connections)
	mux.HandleFunc("POST /api/direct/connections", h.Save)
	mux.HandleFunc("POST /api/direct/connections/test", h.Test)
	mux.HandleFunc("POST /api/direct/mount", h.Mount)
	mux.HandleFunc("GET /api/direct/mount", h.MountStatus)
	mux.HandleFunc("POST /api/direct/browse", h.Browse)
	mux.HandleFunc("POST /api/direct/files/preview", h.PreviewFile)
	mux.HandleFunc("POST /api/direct/files", h.UploadFile)
	mux.HandleFunc("POST /api/direct/folders", h.CreateFolder)
	mux.HandleFunc("DELETE /api/direct/files", h.DeleteEntry)
	mux.HandleFunc("POST /api/direct/files/transfer", h.CreateTransfer)
	mux.HandleFunc("GET /api/direct/files/transfer/{token}", h.ServeTransfer)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			http.Error(w, "Dashboard unavailable. Build Freesync with make build.", http.StatusServiceUnavailable)
			return
		}
		http.NotFound(w, r)
	})
	return mux
}
