package route

import "net/http"

type LocalHandlers struct {
	HostStatus, StartHost, StopHost, TestHost, Backup, Restore, BackupToken http.HandlerFunc
	MountStatus, MountManaged, AuthorizeMount, CompleteMount                http.HandlerFunc
}

// Local registers controls for the computer running the loopback dashboard.
func Local(api http.Handler, h LocalHandlers) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/local/host", h.HostStatus)
	mux.HandleFunc("POST /api/local/host", h.StartHost)
	mux.HandleFunc("DELETE /api/local/host", h.StopHost)
	mux.HandleFunc("POST /api/local/host/test", h.TestHost)
	mux.HandleFunc("POST /api/local/host/backup", h.Backup)
	mux.HandleFunc("POST /api/local/host/backup-token", h.BackupToken)
	mux.HandleFunc("POST /api/local/host/restore", h.Restore)
	mux.HandleFunc("GET /api/local/mount", h.MountStatus)
	mux.HandleFunc("POST /api/local/mount", h.MountManaged)
	mux.HandleFunc("POST /api/local/mount/authorize", h.AuthorizeMount)
	mux.HandleFunc("POST /api/local/mount/complete", h.CompleteMount)
	mux.Handle("/", api)
	return mux
}
