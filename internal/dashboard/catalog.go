package dashboard

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"path"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/devchux/freesync/internal/config"
	"github.com/devchux/freesync/internal/database"
	"github.com/devchux/freesync/internal/service"
)

func (d *dashboardStorage) catalog(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	cfg, err := config.MountDatabaseConfig(filepath.Join(d.dir, "settings.json"))
	if err != nil {
		http.Error(w, "Couldn’t load the catalog configuration", http.StatusInternalServerError)
		return
	}
	if cfg.Type == database.SQLite && cfg.Address == "" {
		cfg.Address = filepath.Join(d.dir, "freesync.sqlite")
	}
	db, err := database.Open(ctx, cfg)
	if err != nil {
		http.Error(w, "Couldn’t open the catalog", http.StatusInternalServerError)
		return
	}
	defer db.Close()
	query := "SELECT folder, path, directory, size, modified FROM catalog_entries"
	params := r.URL.Query()
	var args []any
	if params.Has("storage") {
		folder := params.Get("folder")
		if folder != "" && (folder == "." || !fs.ValidPath(folder)) {
			http.Error(w, "Invalid folder", http.StatusBadRequest)
			return
		}
		prefix := ""
		if folder != "" {
			prefix = folder + "/"
		}
		length := utf8.RuneCountInString(prefix)
		switch cfg.Type {
		case database.PostgreSQL:
			query += " WHERE folder = $1 AND substr(path, 1, $2) = $3 AND substr(path, $4) NOT LIKE '%/%'"
		case database.MySQL:
			length = len(prefix)
			query += " WHERE folder_hash = UNHEX(SHA2(?, 256)) AND substr(path, 1, ?) = ? AND substr(path, ?) NOT LIKE '%/%'"
		default:
			query += " WHERE folder = ? AND substr(path, 1, ?) = ? AND substr(path, ?) NOT LIKE '%/%'"
		}
		args = []any{params.Get("storage"), length, prefix, length + 1}
	} else {
		query += " WHERE path NOT LIKE '%/%'"
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		http.Error(w, "Couldn’t read the catalog", http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	type item struct {
		service.CatalogEntry
		Storage string `json:"storage"`
	}
	result := make([]item, 0)
	for rows.Next() {
		var entry item
		var modified int64
		if err := rows.Scan(&entry.Storage, &entry.Path, &entry.Directory, &entry.Size, &modified); err != nil {
			http.Error(w, "Couldn’t read the catalog", http.StatusInternalServerError)
			return
		}
		if modified != 0 {
			value := time.Unix(0, modified).UTC()
			entry.Modified = &value
		}
		result = append(result, entry)
	}
	if rows.Err() != nil {
		http.Error(w, "Couldn’t read the catalog", http.StatusInternalServerError)
		return
	}
	dashboardJSON(w, http.StatusOK, result)
}

// connectionInventory uses the same directory semantics as the storage browser,
// including empty folders and provider-specific folder markers.
func (d *dashboardStorage) connectionInventory(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Passphrase string `json:"passphrase"`
		Trash      bool   `json:"trash"`
	}
	if !localJSON(w, r, &input) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	cfg, err := savedStorage(d.dir, r.PathValue("connection"), input.Passphrase)
	if err != nil {
		http.Error(w, "Couldn’t unlock this connection", http.StatusUnprocessableEntity)
		return
	}
	store, err := service.NewStorage(ctx, cfg.StorageConfig)
	if err != nil {
		http.Error(w, "Couldn’t open this connection", http.StatusUnprocessableEntity)
		return
	}
	result := make([]service.CatalogEntry, 0)
	pending := []string{""}
	if input.Trash {
		pending[0] = ".Trashes"
	}
	for len(pending) > 0 {
		folder := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		entries, err := store.ReadDir(ctx, folder)
		if input.Trash && folder == ".Trashes" && errors.Is(err, fs.ErrNotExist) {
			break
		}
		if err != nil {
			http.Error(w, "Couldn’t list this connection", http.StatusUnprocessableEntity)
			return
		}
		for _, entry := range entries {
			if input.Trash && folder == ".Trashes" {
				if entry.Directory && entry.Name != "" && strings.Trim(entry.Name, "0123456789") == "" {
					pending = append(pending, path.Join(folder, entry.Name))
				}
				continue
			}
			key := path.Join(folder, entry.Name)
			row := service.CatalogEntry{Path: key, Directory: entry.Directory}
			if entry.Directory {
				pending = append(pending, key)
			} else {
				row.Size = entry.File.Size
			}
			if modified := entry.File.LastModified; !modified.IsZero() && (!entry.Directory || entry.File.Key == key+"/") {
				row.Modified = &modified
			}
			result = append(result, row)
		}
	}
	dashboardJSON(w, http.StatusOK, result)
}
