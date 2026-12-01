package route

import (
	"log"
	"net/http"

	"github.com/devchux/freesync/internal/httpapi"
)

// New registers the read-only daemon API.
func New[S, F any](status func() S, files func() F) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, status())
	})
	mux.HandleFunc("GET /api/files", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, files())
	})

	return mux
}

func writeJSON(w http.ResponseWriter, value any) {
	if err := httpapi.WriteLocalJSON(w, http.StatusOK, value); err != nil {
		log.Printf("Write API response: %v", err)
	}
}
