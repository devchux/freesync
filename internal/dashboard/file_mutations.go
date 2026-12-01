package dashboard

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/devchux/freesync/internal/cache"
	"github.com/devchux/freesync/internal/config"
	"github.com/devchux/freesync/internal/service"
	"github.com/devchux/freesync/internal/storage"
)

type fileDestination struct {
	ConnectionID string `json:"connectionId"`
	Passphrase   string `json:"passphrase"`
	Folder       string `json:"folder"`
	Name         string `json:"name"`
}

func (d *dashboardStorage) uploadFile(w http.ResponseWriter, r *http.Request) {
	if !localMutation(w, r) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, (1<<30)+(64<<10))
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "Uploads are limited to 1 GiB per file", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "Invalid file upload", http.StatusBadRequest)
		}
		return
	}
	defer r.MultipartForm.RemoveAll()
	file, header, err := r.FormFile("file")
	if err != nil || len(r.MultipartForm.File["file"]) != 1 {
		if file != nil {
			file.Close()
		}
		http.Error(w, "Choose one file to upload", http.StatusBadRequest)
		return
	}
	defer file.Close()
	if header.Size > 1<<30 {
		http.Error(w, "Uploads are limited to 1 GiB per file", http.StatusRequestEntityTooLarge)
		return
	}
	d.addStorageEntry(w, r, fileDestination{
		ConnectionID: r.FormValue("connectionId"),
		Passphrase:   r.FormValue("passphrase"),
		Folder:       r.FormValue("folder"),
		Name:         header.Filename,
	}, file)
}

func (d *dashboardStorage) createFolder(w http.ResponseWriter, r *http.Request) {
	var destination fileDestination
	if localJSON(w, r, &destination) {
		d.addStorageEntry(w, r, destination, nil)
	}
}

func (d *dashboardStorage) addStorageEntry(w http.ResponseWriter, r *http.Request, destination fileDestination, file io.ReadSeeker) {
	name := destination.Name
	if !fs.ValidPath(name) || name == "." || strings.TrimSpace(name) == "" ||
		strings.ContainsAny(name, "/\\\x00") ||
		(destination.Folder != "" && (destination.Folder == "." || !fs.ValidPath(destination.Folder) || strings.ContainsAny(destination.Folder, "\\\x00"))) {
		http.Error(w, "Invalid file or folder name", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	cfg, err := savedStorage(d.dir, destination.ConnectionID, destination.Passphrase)
	if err != nil {
		http.Error(w, "Couldn’t open the storage connection", http.StatusUnprocessableEntity)
		return
	}
	store, err := service.NewStorage(ctx, cfg.StorageConfig)
	if err != nil {
		http.Error(w, "Couldn’t open the storage connection", http.StatusUnprocessableEntity)
		return
	}

	d.fileMutations.Lock()
	defer d.fileMutations.Unlock()
	key := path.Join(destination.Folder, name)
	entries, err := store.ReadDir(ctx, destination.Folder)
	if err == nil {
		for _, entry := range entries {
			if entry.Name == name {
				http.Error(w, "A file or folder with that name already exists", http.StatusConflict)
				return
			}
		}
		if file == nil {
			err = store.MakeDirectory(ctx, key)
		} else {
			err = store.New(ctx, key, file)
		}
	}
	switch {
	case err == nil:
		if disk, err := cache.OpenDisk(config.StorageCachePath(d.dir, cfg.StorageConfig)); err == nil {
			invalidateBrowserMetadata(disk, key)
			disk.Close()
		}
		w.WriteHeader(http.StatusCreated)
	case errors.Is(err, fs.ErrExist), errors.Is(err, service.ErrObjectExists):
		http.Error(w, "A file or folder with that name already exists", http.StatusConflict)
	case errors.Is(err, storage.ErrUploadTooLarge):
		http.Error(w, "The file exceeds the storage provider’s upload limit", http.StatusRequestEntityTooLarge)
	case file == nil && errors.Is(err, fs.ErrPermission):
		http.Error(w, "This connection could not create the folder", http.StatusUnprocessableEntity)
	default:
		http.Error(w, "Couldn’t add the item. Check the storage connection and its write permissions", http.StatusUnprocessableEntity)
	}
}

func invalidateBrowserMetadata(disk *cache.Disk, key string) {
	if disk == nil {
		return
	}
	parent := path.Dir(key)
	if parent == "." {
		parent = ""
	}
	disk.DeleteMetadata("dir:" + parent)
	disk.DeleteMetadata("dir:" + key)
	disk.DeleteMetadata("file:" + key)
}
