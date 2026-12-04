package managed

import (
	"context"
	"database/sql"
	"encoding/json"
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
	"github.com/devchux/freesync/internal/chunks"
	"github.com/devchux/freesync/internal/database"
	"github.com/devchux/freesync/internal/storage"
)

func (s *Server) stat(ctx context.Context, drive, key string) (storage.FileInfo, error) {
	file, err := s.queries().ManagedFileByPath(ctx, drive, key)
	return storage.FileInfo{Object: managedObject(file), Revision: file.Revision}, err
}

func managedObject(file database.ManagedFile) storage.Object {
	object := storage.Object{Symlink: strings.HasPrefix(file.Revision, storage.SymlinkPrefix), Key: file.Path, Size: file.Size}
	if file.Modified != 0 {
		object.LastModified = time.Unix(0, file.Modified).UTC()
	}
	if file.Created != 0 {
		created := time.Unix(0, file.Created).UTC()
		object.Created = &created
	}
	return object
}

func (s *Server) list(ctx context.Context, drive, prefix string) ([]storage.Object, error) {
	files, err := s.queries().ManagedFilesByPrefix(ctx, drive, prefix, prefix)
	if err != nil {
		return nil, err
	}
	var objects []storage.Object
	for _, file := range files {
		objects = append(objects, managedObject(file))
	}
	return objects, nil
}

const objectPrefix = ".freesync-managed/"

func (s *Server) files(w http.ResponseWriter, r *http.Request, drive, member string, writable bool) error {
	ctx := r.Context()
	key, action := r.URL.Query().Get("path"), r.PathValue("action")
	switch {
	case r.Method == http.MethodGet && action == "access":
		if _, err := s.queries().ManagedDriveByID(ctx, drive); err != nil {
			return err
		}
		return json.NewEncoder(w).Encode(writable)
	case r.Method == http.MethodGet && (action == "patch-support" || action == "chunk-upload-support" || action == "small-file-support"):
		return json.NewEncoder(w).Encode(writable)
	case r.Method == http.MethodGet && action == "export":
		return s.archive(w, ctx, drive, false)
	case r.Method == http.MethodGet && action == "list-directory":
		page, err := s.directoryPage(ctx, drive, r.URL.Query().Get("prefix"), r.URL.Query().Get("after"))
		if err != nil {
			return err
		}
		return json.NewEncoder(w).Encode(page)
	case r.Method == http.MethodGet && action == "list":
		objects, err := s.list(ctx, drive, r.URL.Query().Get("prefix"))
		if err != nil {
			return err
		}
		return json.NewEncoder(w).Encode(objects)
	}
	if !validPath(key) {
		w.WriteHeader(http.StatusBadRequest)
		return nil
	}
	switch {
	case r.Method == http.MethodPut && (action == "small-file" || action == "symlink"):
		return s.commitSmallFile(w, r, drive, member, key)
	case action == "write-session":
		if !writable {
			return fs.ErrPermission
		}
		return s.writeSession(w, r, drive, member, key)
	case action == "trash-item" && (r.Method == http.MethodPost || r.Method == http.MethodDelete):
		return s.mutateTrash(r, drive, key)
	case r.Method == http.MethodPost && action == "move-file":
		return s.moveFile(r, drive, key)
	case r.Method == http.MethodGet && action == "directory":
		file, err := s.queries().ManagedFileByPath(ctx, drive, key+"/")
		if errors.Is(err, sql.ErrNoRows) {
			return json.NewEncoder(w).Encode("")
		}
		if err != nil {
			return err
		}
		return json.NewEncoder(w).Encode(file.Revision)
	case action == "directory":
		return s.mutateDirectory(r, drive, key)
	case r.Method == http.MethodGet && action == "stat":
		file, err := s.stat(ctx, drive, key)
		if err != nil {
			return err
		}
		if id := r.URL.Query().Get("commit"); id != "" {
			receipt, err := s.queries().ManagedCommitByID(ctx, drive, member, id)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if err == nil && receipt.Path == key && receipt.PublishedRevision == file.Revision {
				file.CommitID = id
			}
		}
		return json.NewEncoder(w).Encode(file)
	case r.Method == http.MethodGet && action == "preview":
		return s.previewFile(w, r, drive, key)
	case (r.Method == http.MethodGet || r.Method == http.MethodHead) && action == "download":
		return s.downloadFile(w, r, drive, key)
	case r.Method == http.MethodGet && action == "read":
		return s.readFileRange(w, r, drive, key)
	case (r.Method == http.MethodPut || r.Method == http.MethodDelete) && action == "file":
		return s.commit(r, drive, member, key, func(dst io.Writer) (int64, error) {
			return io.Copy(dst, r.Body)
		})
	case r.Method == http.MethodPost && action == "chunk-plan":
		return s.planChunks(w, r, drive, member, key)
	case r.Method == http.MethodPost && action == "file":
		return s.commitChunks(r, drive, member, key)
	case r.Method == http.MethodPatch && action == "file":
		return s.patch(r, drive, member, key)
	case r.Method == http.MethodGet && action == "versions":
		return s.listVersions(w, r, drive, key)
	case r.Method == http.MethodPost && action == "restore":
		return s.restoreVersion(r, drive, member, key)
	default:
		w.WriteHeader(http.StatusNotFound)
		return nil
	}
}

func (s *Server) read(ctx context.Context, file storage.FileInfo, offset int64, buffer []byte) error {
	s.readsOnce.Do(func() {
		s.manifests = cache.New[string, chunks.Manifest](time.Minute, 8)
		s.reads = cache.NewReader(context.Background(), revisionRanges{s}, nil, 30*time.Second)
	})
	// A revision remains the same when renamed or retired into history.
	file = storage.FileInfo{Object: storage.Object{Size: file.Size}, Revision: file.Revision}
	n, err := s.reads.Read(ctx, file, new(cache.ReadPattern), offset, buffer)
	if err == nil && n != len(buffer) {
		err = io.ErrUnexpectedEOF
	}
	return err
}

type revisionRanges struct{ server *Server }

func (r revisionRanges) ReadRange(ctx context.Context, file storage.FileInfo, offset int64, buffer []byte) (int, error) {
	s := r.server
	if !strings.HasPrefix(file.Revision, chunkRevisionPrefix) {
		err := readObject(ctx, s.Contents, objectPrefix+file.Revision, offset, buffer)
		if err != nil {
			return 0, err
		}
		return len(buffer), nil
	}
	manifest, err := s.manifests.Load(file.Revision, func() (chunks.Manifest, error) {
		return loadManifest(ctx, s.Contents, file.Revision)
	})
	if err != nil {
		return 0, err
	}
	return manifest.ReadAt(buffer, offset, func(chunk chunks.Chunk, within int64, data []byte) error {
		return readObject(ctx, s.Contents, chunkKey(chunk), within, data)
	})
}

func (s *Server) downloadFile(w http.ResponseWriter, r *http.Request, drive, key string) error {
	ctx := r.Context()
	file, err := s.stat(ctx, drive, key)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(key)}))
	w.Header().Set("Content-Length", strconv.FormatInt(file.Size, 10))
	if r.Method == http.MethodGet {
		if err := s.copyRevision(ctx, w, file.Revision, file.Size); err != nil {
			panic(http.ErrAbortHandler)
		}
	}
	return nil
}

func (s *Server) readFileRange(w http.ResponseWriter, r *http.Request, drive, key string) error {
	ctx := r.Context()
	file, err := s.stat(ctx, drive, key)
	if err != nil {
		return err
	}
	if file.Revision != r.URL.Query().Get("revision") {
		return storage.ErrFileChanged
	}
	offset, offsetErr := strconv.ParseInt(r.URL.Query().Get("offset"), 10, 64)
	size, sizeErr := strconv.Atoi(r.URL.Query().Get("size"))
	if offsetErr != nil || sizeErr != nil || offset < 0 || size < 1 || size > 16<<20 || offset > file.Size || int64(size) > file.Size-offset {
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return nil
	}
	buffer := make([]byte, size)
	if err := s.read(ctx, file, offset, buffer); err != nil {
		return err
	}
	_, err = w.Write(buffer)
	return err
}

func (s *Server) previewFile(w http.ResponseWriter, r *http.Request, drive, key string) error {
	contentType := storage.PreviewContentType(key)
	if contentType == "" {
		w.WriteHeader(http.StatusUnsupportedMediaType)
		return nil
	}
	file, err := s.stat(r.Context(), drive, key)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; style-src 'unsafe-inline'; img-src data:")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	source := previewReaderAt{ctx: r.Context(), server: s, file: file}
	http.ServeContent(w, r, path.Base(key), file.LastModified, io.NewSectionReader(source, 0, file.Size))
	return nil
}

type previewReaderAt struct {
	ctx    context.Context
	server *Server
	file   storage.FileInfo
}

func (p previewReaderAt) ReadAt(buffer []byte, offset int64) (int, error) {
	if err := p.server.read(p.ctx, p.file, offset, buffer); err != nil {
		return 0, err
	}
	return len(buffer), nil
}
