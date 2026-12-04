package managed

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"hash/fnv"
	"io"
	"io/fs"
	"log"
	"net/http"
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

func permission(writable bool) int64 {
	if writable {
		return 1
	}
	return 0
}

func (s *Server) queries() database.ManagedQueries {
	return database.NewManagedQueries(s.DB, s.DatabaseType)
}
