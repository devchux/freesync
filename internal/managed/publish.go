package managed

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"time"

	"github.com/devchux/freesync/internal/chunks"
	"github.com/devchux/freesync/internal/database"
	"github.com/devchux/freesync/internal/storage"
)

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
		if err := checkFilePathCollision(ctx, queries, drive, key); err != nil {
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
		if err := checkFilePathCollision(ctx, queries, drive, key); err != nil {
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
	switch {
	case deleting:
		err = queries.ReplaceManagedRevision(ctx, drive, key, revision, "", 0, 0)
	case revision == "":
		modified := now.UnixNano()
		err = queries.InsertManagedFile(ctx, drive, key, next, size, modified, modified)
	default:
		err = queries.ReplaceManagedRevision(ctx, drive, key, revision, next, size, now.UnixNano())
	}
	if errors.Is(err, sql.ErrNoRows) {
		return storage.ErrFileChanged
	}
	if err != nil {
		return err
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

func checkFilePathCollision(ctx context.Context, queries database.ManagedQueries, drive, key string) error {
	_, err := queries.ManagedPathCollision(ctx, drive, key+"/", key)
	switch {
	case err == nil:
		return storage.ErrFileChanged
	case errors.Is(err, sql.ErrNoRows):
		return nil
	default:
		return err
	}
}
