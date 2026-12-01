package dashboard

import (
	"context"
	"net/http"
	"path/filepath"
	"time"

	"github.com/devchux/freesync/internal/config"
	"github.com/devchux/freesync/internal/database"
	"github.com/devchux/freesync/internal/drive"
	"github.com/devchux/freesync/internal/managed"
)

func (d *dashboardStorage) mountManaged(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Server, Drive, Email, Password string
		Writable                       bool
	}
	if !localJSON(w, r, &input) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	account, token, err := managed.Login(ctx, input.Server, input.Email, input.Password)
	if err != nil {
		http.Error(w, "Couldn’t sign in. Check the server address, email, and password", http.StatusUnprocessableEntity)
		return
	}
	d.mountAuthorized(w, r, input.Server, input.Drive, account, token, input.Writable)
}

func (d *dashboardStorage) mountAuthorized(w http.ResponseWriter, r *http.Request, server, name string, account managed.Account, token string, writable bool) {
	if d.mountDrive == nil {
		http.Error(w, "Mounting requires a mount-enabled FreeSync build", http.StatusNotImplemented)
		return
	}
	mountCtx := d.reserveMount("")
	if mountCtx == nil {
		http.Error(w, "A drive is already mounted or starting", http.StatusConflict)
		return
	}
	started := false
	defer func() {
		if !started {
			d.finishMount("idle")
		}
	}()
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	detach := context.AfterFunc(mountCtx, cancel)
	defer detach()
	client, err := managed.NewClient(server, name, token)
	if err == nil {
		err = client.CheckAccess(ctx)
	}
	if ctx.Err() != nil {
		w.WriteHeader(http.StatusRequestTimeout)
		return
	}
	if err != nil {
		http.Error(w, "Couldn’t access this drive. Check its name and accept any pending invitation", http.StatusForbidden)
		return
	}
	spool := config.ManagedQueuePath(d.dir, server, name, account.ID)
	var writes *drive.WriteConfig
	if writable {
		if !client.WritableMount() {
			http.Error(w, "This account has read-only access", http.StatusForbidden)
			return
		}
		settings := filepath.Join(d.dir, "settings.json")
		db, err := config.MountDatabaseConfig(settings)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		if db.Type == database.SQLite && db.Address == "" {
			db.Address = filepath.Join(spool, "queue.sqlite")
		}
		writes = &drive.WriteConfig{SpoolDir: spool, Database: db}
	}
	if ctx.Err() != nil || mountCtx.Err() != nil {
		w.WriteHeader(http.StatusRequestTimeout)
		return
	}
	d.launchMount(mountCtx, client, writes, "", filepath.Join(spool, "read-cache.sqlite"))
	started = true
	w.WriteHeader(http.StatusAccepted)
}
