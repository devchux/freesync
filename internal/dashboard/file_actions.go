package dashboard

import (
	"archive/zip"
	"bufio"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/devchux/freesync/internal/cache"
	"github.com/devchux/freesync/internal/service"
	"github.com/devchux/freesync/internal/storage"
)

type fileAction struct {
	ConnectionID string `json:"connectionId"`
	Passphrase   string `json:"passphrase"`
	Path         string `json:"path"`
	Directory    bool   `json:"directory"`
	Preview      bool   `json:"preview"`
}

type fileTransfer struct {
	store     *service.Storage
	file      storage.FileInfo
	item      fileAction
	mime      string
	until     time.Time
	cachePath string
}

func (d *dashboardStorage) openFileAction(w http.ResponseWriter, r *http.Request) (fileAction, *service.Storage, string) {
	var item fileAction
	if !localJSON(w, r, &item) {
		return item, nil, ""
	}
	if !fs.ValidPath(item.Path) || item.Path == "." || strings.ContainsAny(item.Path, "\\\x00") {
		http.Error(w, "Invalid file or folder path", http.StatusBadRequest)
		return item, nil, ""
	}
	store, cachePath, err := d.openSavedStorage(r.Context(), item.ConnectionID, item.Passphrase)
	item.Passphrase = ""
	if err == nil {
		parent := path.Dir(item.Path)
		if parent == "." {
			parent = ""
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		entries, err := store.ReadDir(ctx, parent)
		if err == nil {
			for _, entry := range entries {
				if entry.Name == path.Base(item.Path) && entry.Directory == item.Directory {
					return item, store, cachePath
				}
			}
		}
		http.Error(w, "Couldn’t find the file or folder", http.StatusNotFound)
		return item, nil, ""
	}
	http.Error(w, "Couldn’t open the storage connection", http.StatusUnprocessableEntity)
	return item, nil, ""
}

func (d *dashboardStorage) deleteEntry(w http.ResponseWriter, r *http.Request) {
	item, store, cachePath := d.openFileAction(w, r)
	if store == nil {
		return
	}
	d.fileMutations.Lock()
	defer d.fileMutations.Unlock()

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	disk, _ := cache.OpenDisk(cachePath)
	if disk != nil {
		defer disk.Close()
	}
	if item.Directory {
		directories := make(map[string]bool)
		handled, err := store.DeleteBrowserTree(ctx, item.Path, func(key string) {
			if disk == nil {
				return
			}
			disk.DeleteMetadata("file:" + key)
			for dir := key; dir != item.Path && !directories[dir]; dir = path.Dir(dir) {
				disk.DeleteMetadata("dir:" + dir)
				directories[dir] = true
			}
		})
		if handled {
			invalidateBrowserMetadata(disk, item.Path)
			if err != nil {
				http.Error(w, "Couldn’t finish deleting the item. Refresh the folder before retrying", http.StatusUnprocessableEntity)
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}
	err := walkStorage(ctx, store, item.Path, item.Directory, nil, func(key string, directory bool) error {
		var err error
		if directory {
			err = store.RemoveBrowserDirectory(ctx, key)
		} else {
			err = store.Delete(ctx, key)
		}
		if err == nil {
			invalidateBrowserMetadata(disk, key)
		}
		return err
	})
	if err != nil {
		http.Error(w, "Couldn’t finish deleting the item. Refresh the folder before retrying", http.StatusUnprocessableEntity)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (d *dashboardStorage) createTransfer(w http.ResponseWriter, r *http.Request) {
	item, store, cachePath := d.openFileAction(w, r)
	if store == nil {
		return
	}
	transfer := fileTransfer{store: store, item: item, cachePath: cachePath, until: time.Now().Add(time.Hour)}
	if item.Preview {
		transfer.mime = storage.PreviewContentType(item.Path)
		if item.Directory || transfer.mime == "" {
			http.Error(w, "Preview unavailable for this file type", http.StatusUnsupportedMediaType)
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	var err error
	if item.Directory {
		_, err = store.ReadDir(ctx, item.Path)
	} else {
		transfer.file, err = store.Stat(ctx, item.Path)
	}
	if err != nil {
		http.Error(w, "Couldn’t open the item", http.StatusUnprocessableEntity)
		return
	}

	token := rand.Text() + rand.Text()
	d.mu.Lock()
	if d.transfers == nil {
		d.transfers = make(map[string]fileTransfer)
	}
	for key, old := range d.transfers {
		if time.Now().After(old.until) {
			delete(d.transfers, key)
		}
	}
	if len(d.transfers) >= 128 {
		var oldestKey string
		var oldest time.Time
		for key, entry := range d.transfers {
			if oldestKey == "" || entry.until.Before(oldest) {
				oldestKey, oldest = key, entry.until
			}
		}
		delete(d.transfers, oldestKey)
	}
	d.transfers[token] = transfer
	d.mu.Unlock()
	dashboardJSON(w, http.StatusCreated, struct {
		URL string `json:"url"`
	}{"/api/direct/files/transfer/" + token})
}

func (d *dashboardStorage) serveTransfer(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	d.mu.Lock()
	transfer, ok := d.transfers[token]
	if ok && ((!transfer.item.Preview && r.Method == http.MethodGet) || time.Now().After(transfer.until)) {
		delete(d.transfers, token)
	}
	d.mu.Unlock()
	if !ok || time.Now().After(transfer.until) {
		http.NotFound(w, r)
		return
	}

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	item, store := transfer.item, transfer.store
	name := path.Base(item.Path)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; style-src 'unsafe-inline'; img-src data:")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	disk, _ := cache.OpenDisk(transfer.cachePath)
	if disk != nil {
		defer disk.Close()
	}
	reader := cache.NewReader(ctx, store, disk, 30*time.Second)

	if item.Preview {
		w.Header().Set("Content-Type", transfer.mime)
		source := &remoteFile{ctx: ctx, reader: reader, file: transfer.file}
		http.ServeContent(w, r, name, transfer.file.LastModified, source)
		return
	}
	if item.Directory {
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name + ".zip"}))
		w.Header().Set("Content-Type", "application/zip")
		archive := zip.NewWriter(w)
		err := walkStorage(ctx, store, item.Path, true, func(key string, directory bool) error {
			relative := strings.TrimPrefix(key, path.Dir(item.Path)+"/")
			if directory {
				_, err := archive.Create(relative + "/")
				return err
			}
			file, err := store.Stat(ctx, key)
			if err != nil {
				return err
			}
			entry, err := archive.CreateHeader(&zip.FileHeader{Name: relative, Method: zip.Store})
			if err == nil {
				err = copyTransfer(ctx, entry, store, reader, file)
			}
			return err
		}, nil)
		if err != nil || archive.Close() != nil {
			panic(http.ErrAbortHandler)
		}
		return
	}

	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(transfer.file.Size, 10))
	if err := copyTransfer(ctx, w, store, reader, transfer.file); err != nil {
		panic(http.ErrAbortHandler)
	}
}

func copyTransfer(ctx context.Context, dst io.Writer, store *service.Storage, reader *cache.Reader, file storage.FileInfo) error {
	if file.Revision == "" || !store.RangeDownloads() {
		body, err := store.Open(ctx, file.Key)
		if err != nil {
			return err
		}
		defer body.Close()
		_, err = io.CopyN(dst, body, file.Size)
		return err
	}
	source := &remoteFile{ctx: ctx, reader: reader, file: file}
	_, err := io.CopyBuffer(dst, source, make([]byte, min(max(file.Size, 1), 4<<20)))
	return err
}

func walkStorage(ctx context.Context, store *service.Storage, key string, directory bool, before, after func(string, bool) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if before != nil {
		if err := before(key, directory); err != nil {
			return err
		}
	}
	if directory {
		entries, err := store.ReadDir(ctx, key)
		if err != nil {
			if after != nil && errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		for _, entry := range entries {
			if strings.ContainsAny(entry.Name, "\\\x00") {
				return errors.New("invalid entry name")
			}
			if err := walkStorage(ctx, store, key+"/"+entry.Name, entry.Directory, before, after); err != nil {
				return err
			}
		}
	}
	if after != nil {
		return after(key, directory)
	}
	return nil
}

type remoteFile struct {
	ctx     context.Context
	reader  *cache.Reader
	pattern cache.ReadPattern
	file    storage.FileInfo
	offset  int64
	buffer  *bufio.Reader
}

func (f *remoteFile) Read(p []byte) (int, error) {
	if f.buffer == nil {
		f.buffer = bufio.NewReaderSize(readerFunc(func(p []byte) (int, error) {
			if f.offset >= f.file.Size {
				return 0, io.EOF
			}
			n, err := f.reader.Read(f.ctx, f.file, &f.pattern, f.offset, p)
			f.offset += int64(n)
			if n == 0 && err == nil {
				err = io.ErrUnexpectedEOF
			}
			return n, err
		}), 1<<20)
	}
	return f.buffer.Read(p)
}

func (f *remoteFile) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		offset += f.offset
		if f.buffer != nil {
			offset -= int64(f.buffer.Buffered())
		}
	case io.SeekEnd:
		offset += f.file.Size
	}
	if offset < 0 {
		return 0, errors.New("invalid file offset")
	}
	f.offset, f.buffer = offset, nil
	return offset, nil
}

type readerFunc func([]byte) (int, error)

func (read readerFunc) Read(p []byte) (int, error) { return read(p) }

func (d *dashboardStorage) restoreTrash(w http.ResponseWriter, r *http.Request) {
	d.fileMutations.Lock()
	defer d.fileMutations.Unlock()
	item, store, cachePath := d.openFileAction(w, r)
	if store == nil {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	err := store.RestoreTrash(ctx, item.Path, item.Directory)
	if disk, openErr := cache.OpenDisk(cachePath); openErr == nil {
		invalidateBrowserMetadata(disk, item.Path)
		invalidateBrowserMetadata(disk, path.Base(item.Path))
		disk.Close()
	}
	switch {
	case err == nil:
		w.WriteHeader(http.StatusNoContent)
	case errors.Is(err, fs.ErrInvalid):
		http.Error(w, "Invalid Trash item", http.StatusBadRequest)
	case errors.Is(err, fs.ErrExist), errors.Is(err, storage.ErrFileChanged):
		http.Error(w, "The item changed or the storage root already contains that name", http.StatusConflict)
	default:
		http.Error(w, "Couldn’t finish restoring the item. Refresh Files and Trash before retrying", http.StatusUnprocessableEntity)
	}
}
