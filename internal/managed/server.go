package managed

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash/fnv"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/devchux/freesync/internal/cache"
	"github.com/devchux/freesync/internal/chunks"
	"github.com/devchux/freesync/internal/database"
	"github.com/devchux/freesync/internal/storage"
)

type Contents interface {
	storage.Reader
	New(context.Context, string, io.ReadSeeker) error
	Delete(context.Context, string) error
}

type Server struct {
	DB           *sql.DB
	DatabaseType string
	Contents     Contents
	mu           sync.RWMutex
	drives       [64]sync.RWMutex
	smallCommits [64]sync.Mutex
	chunkSweep   chunkSweep
	reclaimMu    sync.Mutex
	reservations map[string]struct{}
	authMu       sync.Mutex
	authWindow   time.Time
	authAttempts int
	mounts       mountGrants
	readsOnce    sync.Once
	reads        *cache.Reader
	manifests    *cache.Cache[string, chunks.Manifest]
}

func secret() string { return rand.Text() + rand.Text() }
func digest(value string) string {
	hash := sha256.Sum256([]byte(value))
	return hex.EncodeToString(hash[:])
}

func validPath(key string) bool {
	return len(key) <= 2048 && key != "." && fs.ValidPath(key) && utf8.ValidString(key) && !strings.ContainsAny(key, "\\:\x00")
}

// Protect applies the managed API's origin checks and response headers.
func (s *Server) Protect(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if !sameOrigin(r) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func driveLockIndex(drive string, count int) uint32 {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(drive))
	return hash.Sum32() % uint32(count)
}

// HandleDrive handles operations on an individual managed drive.
func (s *Server) HandleDrive(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	drive, action := r.PathValue("drive"), r.PathValue("action")
	if !validPath(drive) || strings.Contains(drive, "/") || len(drive) > 255 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	// Global operations (accounts, import and reclamation) exclude drive requests.
	if action == "backup" {
		s.mu.Lock()
		defer s.mu.Unlock()
	} else {
		s.mu.RLock()
		defer s.mu.RUnlock()
		lock := &s.drives[driveLockIndex(drive, len(s.drives))]
		if r.Method == http.MethodGet || r.Method == http.MethodHead || action == "small-file" {
			lock.RLock()
			defer lock.RUnlock()
		} else {
			lock.Lock()
			defer lock.Unlock()
		}
	}
	if action == "backup" {
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || token == "" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		var hash string
		err := s.DB.QueryRowContext(ctx, "SELECT token_hash FROM managed_backup_token WHERE id = 1").Scan(&hash)
		if err != nil {
			s.respondError(w, err)
			return
		}
		if subtle.ConstantTimeCompare([]byte(digest(token)), []byte(hash)) != 1 {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		s.respondError(w, s.archive(w, ctx, drive, true))
		return
	}
	account, canWrite, err := s.driveAccount(r, drive, action)
	if err != nil {
		s.accountError(w, err)
		return
	}
	if action == "claim-invite" && r.Method == http.MethodPost {
		s.respondError(w, s.claimInvite(r, drive, account))
		return
	}
	if action == "create" && r.Method == http.MethodPost {
		s.respondError(w, s.createDrive(ctx, drive, account.ID))
		return
	}

	ownerID, err := s.queries().ManagedDriveOwner(ctx, drive)
	if errors.Is(err, sql.ErrNoRows) {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if err != nil {
		s.respondError(w, err)
		return
	}
	owner := ownerID == account.ID
	switch action {
	case "invite-links":
		if !owner {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		s.respondError(w, s.inviteLinks(w, r, drive, account))
		return
	case "invite", "grant", "revoke", "members", "history":
		if !owner {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if action == "history" {
			s.respondError(w, s.historySettings(w, r, drive))
			return
		}
		s.respondError(w, s.manageMembers(w, r, drive, ownerID))
		return
	}
	if action == "accept" && r.Method == http.MethodPost {
		s.respondError(w, s.accept(ctx, drive, account.ID))
		return
	}
	writable := owner
	if !owner {
		grant, err := s.queries().ManagedGrantByAccount(ctx, drive, account.ID)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && grant.Pending != 0) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if err != nil {
			s.respondError(w, err)
			return
		}
		writable = grant.Writable != 0
	}
	writable = writable && canWrite
	if r.Method != http.MethodGet && !(r.Method == http.MethodHead && action == "download") && !writable {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	s.respondError(w, s.files(w, r, drive, account.ID, writable))
}

func (s *Server) respondError(w http.ResponseWriter, err error) {
	if err == nil {
		return
	}
	switch {
	case errors.Is(err, storage.ErrDirectoryNotEmpty):
		w.WriteHeader(http.StatusUnprocessableEntity)
	case errors.Is(err, fs.ErrInvalid):
		w.WriteHeader(http.StatusBadRequest)
	case errors.Is(err, fs.ErrPermission):
		w.WriteHeader(http.StatusForbidden)
	case errors.Is(err, sql.ErrNoRows):
		w.WriteHeader(http.StatusNotFound)
	case errors.Is(err, storage.ErrFileChanged), errors.Is(err, fs.ErrExist):
		w.WriteHeader(http.StatusConflict)
	default:
		log.Printf("Managed request: %v", err)
		w.WriteHeader(http.StatusInternalServerError)
	}
}

func (s *Server) stat(ctx context.Context, drive, key string) (storage.FileInfo, error) {
	file, err := s.queries().ManagedFileByPath(ctx, drive, key)
	return storage.FileInfo{Object: managedObject(file), Revision: file.Revision}, err
}

func managedObject(file database.ManagedFile) storage.Object {
	object := storage.Object{Symlink: strings.HasPrefix(file.Revision, storage.SymlinkPrefix), Key: file.Path, Size: file.Size, LastModified: time.Unix(0, file.Modified).UTC()}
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
	case r.Method == http.MethodPost && action == "move-file":
		return s.moveFile(r, drive, key)
	case r.Method != http.MethodGet && action == "directory":
		return s.mutateDirectory(r, drive, key)
	case r.Method == http.MethodGet && action == "stat":
		file, err := s.stat(ctx, drive, key)
		if err != nil {
			return err
		}
		return json.NewEncoder(w).Encode(file)
	case (r.Method == http.MethodGet || r.Method == http.MethodHead) && action == "download":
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
	case r.Method == http.MethodGet && action == "read":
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

func (s *Server) commit(r *http.Request, drive, member, key string, writeBody func(io.Writer) (int64, error)) error {
	ctx := r.Context()
	return s.publish(r, drive, member, key, func(_ database.ManagedFile, reserve func(bool) (string, error)) (string, int64, error) {
		body, err := os.CreateTemp("", "freesync-save-*")
		if err != nil {
			return "", 0, err
		}
		defer os.Remove(body.Name())
		defer body.Close()
		size, err := writeBody(body)
		if err != nil {
			return "", 0, err
		}
		if _, err := body.Seek(0, io.SeekStart); err != nil {
			return "", 0, err
		}
		chunked := size > chunks.BlockSize
		next, err := reserve(chunked)
		if err != nil {
			return "", 0, err
		}
		if chunked {
			manifest, err := buildManifest(ctx, s.Contents, body)
			if err != nil {
				return "", 0, err
			}
			err = storeManifest(ctx, s.Contents, next, manifest)
			return next, size, err
		}
		return next, size, s.Contents.New(ctx, objectPrefix+next, body)
	})
}

func (s *Server) publish(r *http.Request, drive, member, key string, write func(database.ManagedFile, func(bool) (string, error)) (string, int64, error)) error {
	return s.publishWithReceipt(r, drive, member, key, write, nil)
}

func (s *Server) publishWithReceipt(r *http.Request, drive, member, key string, write func(database.ManagedFile, func(bool) (string, error)) (string, int64, error), receipt func(database.ManagedQueries, string) error) error {
	ctx := r.Context()
	base, id := r.URL.Query().Get("revision"), r.URL.Query().Get("commit")
	deleting := r.Method == http.MethodDelete
	if deleting && base == "" {
		return storage.ErrFileChanged
	}
	current, committed, err := s.writeBase(ctx, drive, member, key, base, id, deleting)
	if err != nil || committed {
		return err
	}
	revision := current.Revision
	queries := s.queries()
	var next, reserved string
	var size int64
	defer func() {
		if reserved != "" {
			s.reclaimMu.Lock()
			delete(s.reservations, reserved)
			s.reclaimMu.Unlock()
		}
		s.reclaim(ctx)
	}()
	if !deleting {
		_, err := queries.ManagedPathCollision(ctx, drive, key+"/", key)
		if err == nil {
			return storage.ErrFileChanged
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		next, size, err = write(current, func(chunked bool) (string, error) {
			revision := secret()
			if chunked {
				revision = chunkRevisionPrefix + revision
			} else if r.PathValue("action") == "symlink" {
				revision = storage.SymlinkPrefix + revision
			}
			s.reclaimMu.Lock()
			defer s.reclaimMu.Unlock()
			if err := queries.InsertManagedReclaim(ctx, revision); err != nil {
				return "", err
			}
			if s.reservations == nil {
				s.reservations = make(map[string]struct{})
			}
			s.reservations[revision] = struct{}{}
			reserved = revision
			return revision, nil
		})
		if err != nil {
			return err
		}
	}
	// Small-file requests hold a shared drive lock so cloud PUTs overlap.
	// Serialize their namespace changes and recheck after the upload.
	if r.PathValue("action") == "small-file" {
		lock := &s.smallCommits[driveLockIndex(drive, len(s.smallCommits))]
		lock.Lock()
		defer lock.Unlock()
		_, committed, err = s.writeBase(ctx, drive, member, key, base, id, false)
		if err != nil || committed {
			return err
		}
		if _, err := queries.ManagedPathCollision(ctx, drive, key+"/", key); err == nil {
			return storage.ErrFileChanged
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	now := time.Now().UTC()
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	queries = database.NewManagedQueries(tx, s.DatabaseType)
	if deleting {
		if err := queries.ReplaceManagedRevision(ctx, drive, key, revision, "", 0, 0); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return storage.ErrFileChanged
			}
			return err
		}
	} else {
		modified := now.UnixNano()
		if revision == "" {
			err = queries.InsertManagedFile(ctx, drive, key, next, size, modified, modified)
		} else {
			err = queries.ReplaceManagedRevision(ctx, drive, key, revision, next, size, modified)
		}
		if errors.Is(err, sql.ErrNoRows) {
			return storage.ErrFileChanged
		}
		if err != nil {
			return err
		}
	}
	if id != "" {
		if err := queries.InsertManagedCommit(ctx, drive, member, id, key, base, next); err != nil {
			return err
		}
	}
	if next != "" {
		if err := queries.DeleteManagedReclaim(ctx, next); err != nil {
			return err
		}
	}
	if revision != "" {
		policy, err := loadHistoryPolicy(ctx, queries, drive)
		if err != nil {
			return err
		}
		if policy.Enabled {
			if err := queries.InsertManagedVersion(ctx, drive, key, revision, current.Size, current.Modified, now.UnixNano()); err != nil {
				return err
			}
			rows, err := queries.ManagedVersionsByPath(ctx, drive, key)
			if err != nil {
				return err
			}
			if err := pruneVersions(ctx, queries, rows, map[string]historyPolicy{drive: policy}, now); err != nil {
				return err
			}
		} else if err := queries.InsertManagedReclaim(ctx, revision); err != nil {
			return err
		}
	}
	if receipt != nil {
		if err := receipt(queries, next); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func permission(writable bool) int64 {
	if writable {
		return 1
	}
	return 0
}

func (s *Server) queries() database.ManagedQueries {
	return database.NewManagedQueries(s.DB, s.DatabaseType)
}

func (s *Server) writeBase(ctx context.Context, drive, member, key, base, id string, deleting bool) (database.ManagedFile, bool, error) {
	q := s.queries()
	if len(id) > 128 {
		return database.ManagedFile{}, false, fs.ErrInvalid
	}
	if id != "" {
		receipt, err := q.ManagedCommitByID(ctx, drive, member, id)
		switch {
		case err == nil && (receipt.Path != key || receipt.Base != base):
			return database.ManagedFile{}, false, storage.ErrFileChanged
		case err == nil:
			return database.ManagedFile{}, true, nil
		case !errors.Is(err, sql.ErrNoRows):
			return database.ManagedFile{}, false, err
		}
	}
	current, err := q.ManagedFileByPath(ctx, drive, key)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return database.ManagedFile{}, false, err
	}
	if deleting && current.Revision == "" {
		return current, true, nil
	}
	if current.Revision != base {
		return current, false, storage.ErrFileChanged
	}
	return current, false, nil
}
