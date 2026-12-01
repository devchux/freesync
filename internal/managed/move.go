package managed

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"net/http"
	"path"
	"time"

	"github.com/devchux/freesync/internal/database"
	"github.com/devchux/freesync/internal/storage"
)

// moveFile changes the current namespace. Historical versions stay at the
// paths where they were retired, and the source revision remains live.
func (s *Server) moveFile(r *http.Request, drive, source string) error {
	ctx := r.Context()
	defer s.reclaim(ctx)
	params := r.URL.Query()
	destination, sourceRevision, revision := params.Get("destination"), params.Get("sourceRevision"), params.Get("revision")
	if !validPath(destination) || destination == source || sourceRevision == "" || sourceRevision == "*" || revision == "*" {
		return fs.ErrInvalid
	}
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := database.NewManagedQueries(tx, s.DatabaseType)
	from, err := q.ManagedFileByPath(ctx, drive, source)
	if errors.Is(err, sql.ErrNoRows) || err == nil && from.Revision != sourceRevision {
		return storage.ErrFileChanged
	}
	if err != nil {
		return err
	}
	to, err := q.ManagedFileByPath(ctx, drive, destination)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if to.Revision != revision {
		return storage.ErrFileChanged
	}
	if _, err := q.ManagedPathCollision(ctx, drive, destination+"/", destination); err == nil {
		return storage.ErrFileChanged
	} else if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if parent := path.Dir(destination); parent != "." {
		prefix := parent + "/"
		entries, err := q.ManagedFilesByPrefix(ctx, drive, prefix, prefix)
		if err != nil {
			return err
		}
		if len(entries) == 0 {
			return storage.ErrFileChanged
		}
	}
	if err := q.DeleteManagedFile(ctx, drive, source); err != nil {
		return err
	}
	if revision == "" {
		err = q.InsertManagedFile(ctx, drive, destination, from.Revision, from.Size, from.Modified, from.Created)
	} else {
		err = q.UpdateManagedFile(ctx, from.Revision, from.Size, from.Modified, drive, destination)
	}
	if err != nil {
		return err
	}
	if revision != "" {
		if err := retireMovedDestination(ctx, q, drive, destination, to); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func retireMovedDestination(ctx context.Context, q database.ManagedQueries, drive, destination string, to database.ManagedFile) error {
	policy, err := loadHistoryPolicy(ctx, q, drive)
	if err != nil {
		return err
	}
	if !policy.Enabled {
		return q.InsertManagedReclaim(ctx, to.Revision)
	}
	now := time.Now().UTC()
	if err := q.InsertManagedVersion(ctx, drive, destination, to.Revision, to.Size, to.Modified, now.UnixNano()); err != nil {
		return err
	}
	rows, err := q.ManagedVersionsByPath(ctx, drive, destination)
	if err != nil {
		return err
	}
	return pruneVersions(ctx, q, rows, map[string]historyPolicy{drive: policy}, now)
}
