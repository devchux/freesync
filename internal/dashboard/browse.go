package dashboard

import (
	"context"
	"io/fs"
	"net/http"
	"path"
	"time"

	"github.com/devchux/freesync/internal/cache"
)

func (d *dashboardStorage) browse(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ConnectionID string `json:"connectionId"`
		Passphrase   string `json:"passphrase"`
		Folder       string `json:"folder"`
	}
	if !localJSON(w, r, &input) {
		return
	}
	if input.Folder != "" && !fs.ValidPath(input.Folder) {
		http.Error(w, "Invalid folder", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	store, cachePath, err := d.openSavedStorage(ctx, input.ConnectionID, input.Passphrase)
	if err == nil {
		checked := time.Now()
		entries, err := store.ReadDir(ctx, input.Folder)
		if err == nil {
			if disk, err := cache.OpenDisk(cachePath); err == nil {
				disk.PutMetadata(ctx, "dir:"+input.Folder, checked, entries)
				disk.Close()
			}
			type entry struct {
				Name      string     `json:"name"`
				Directory bool       `json:"directory"`
				Size      int64      `json:"size"`
				Modified  *time.Time `json:"modified,omitempty"`
			}
			result := make([]entry, 0, len(entries))
			for _, item := range entries {
				row := entry{Name: item.Name, Directory: item.Directory, Size: item.File.Size}
				if modified := item.File.LastModified; !modified.IsZero() && (!item.Directory || item.File.Key == path.Join(input.Folder, item.Name)+"/") {
					row.Modified = &modified
				}
				result = append(result, row)
			}
			dashboardJSON(w, http.StatusOK, result)
			return
		}
	}
	http.Error(w, "Couldn’t list files. Check the storage credentials and folder", http.StatusUnprocessableEntity)
}
