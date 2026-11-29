package dashboard

import (
	"context"
	"crypto/rand"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/devchux/freesync/internal/managed"
)

type mountRequest struct {
	Server, Drive string
	Writable      bool
}

type pendingMount struct {
	mountRequest
	state, verifier string
	expires         time.Time
}

func (d *dashboardStorage) authorizeMount(w http.ResponseWriter, r *http.Request) {
	var input mountRequest
	if !localJSON(w, r, &input) {
		return
	}
	if d.mountDrive == nil {
		http.Error(w, "Mounting requires a mount-enabled FreeSync build", http.StatusNotImplemented)
		return
	}
	destination, err := managed.MountAuthorizationURL(input.Server)
	if err != nil || input.Drive == "" {
		http.Error(w, "Enter a FreeSync server address and drive name", http.StatusBadRequest)
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.done != nil {
		http.Error(w, "A drive is already mounted or starting", http.StatusConflict)
		return
	}
	pending := pendingMount{input, rand.Text() + rand.Text(), rand.Text() + rand.Text(), time.Now().Add(10 * time.Minute)}
	d.pending = pending
	query := url.Values{"drive": {input.Drive}, "state": {pending.state}, "challenge": {managed.MountChallenge(pending.verifier)}, "callback": {"http://" + r.Host + "/settings/mount-drive"}, "write": {strconv.FormatBool(input.Writable)}}
	dashboardJSON(w, http.StatusOK, struct {
		URL string `json:"url"`
	}{destination + "?" + query.Encode()})
}

func (d *dashboardStorage) completeMount(w http.ResponseWriter, r *http.Request) {
	var input struct{ State, Code string }
	if !localJSON(w, r, &input) {
		return
	}
	d.mu.Lock()
	pending := d.pending
	if input.State == "" || pending.state != input.State || !time.Now().Before(pending.expires) {
		d.mu.Unlock()
		http.Error(w, "Mount authorization expired. Start again", http.StatusConflict)
		return
	}
	d.pending = pendingMount{}
	d.mu.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	account, token, err := managed.RedeemMount(ctx, pending.Server, input.Code, pending.verifier)
	if err != nil {
		http.Error(w, "Couldn’t verify the authorization. Start again", http.StatusUnauthorized)
		return
	}
	d.mountAuthorized(w, r, pending.Server, pending.Drive, account, token, pending.Writable)
}
