package service

import (
	"context"
	"crypto/rand"
	"errors"
	"io/fs"
	"os"
	"path"

	"github.com/devchux/freesync/internal/storage"
)

// RestoreTrash moves a Finder Trash entry to the storage root.
func (s *Storage) RestoreTrash(ctx context.Context, key string, directory bool) error {
	if !storage.TrashRootItem(key) || path.Base(key) == ".Trashes" {
		return fs.ErrInvalid
	}
	destination := path.Base(key)
	entries, err := s.ReadDir(ctx, "")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Name == destination {
			return fs.ErrExist
		}
	}
	var plan []storage.MoveObject
	if directory {
		if mover, ok := s.backend.(interface {
			RenameDirectoryNoReplace(context.Context, string, string) error
		}); ok {
			err = mover.RenameDirectoryNoReplace(ctx, key, destination)
			if !errors.Is(err, storage.ErrNativeMoveUnsupported) {
				return err
			}
		}
		plan, err = s.PlanDirectoryMove(ctx, key, destination)
	} else {
		source, statErr := s.Stat(ctx, key)
		if statErr != nil {
			return statErr
		}
		err = s.MoveFile(ctx, source, destination, "")
		if !errors.Is(err, storage.ErrNativeMoveUnsupported) {
			return err
		}
		plan = []storage.MoveObject{{Source: key, Destination: destination, Revision: source.Revision}}
		err = nil
	}
	if err != nil {
		return err
	}

	for _, item := range plan {
		if item.DestinationRevision != "" {
			return fs.ErrExist
		}
	}
	ids := make([]string, 0, len(plan))
	for _, item := range plan {
		id := rand.Text()
		if err := s.copyTrashObject(ctx, item, id); err != nil {
			// Originals are still intact. Remove only copies owned by this attempt.
			for i, copiedID := range ids {
				if file, err := s.Stat(ctx, plan[i].Destination); err == nil && moveCommitted(file, copiedID) {
					_ = s.CommitDelete(ctx, file.Key, file.Revision)
				}
			}
			return err
		}
		ids = append(ids, id)
	}
	for i, item := range plan {
		if err := s.FinishCopyMove(ctx, item.Source, item.Revision, item.Destination, ids[i]); err != nil {
			return err
		}
	}
	if directory {
		return s.CheckDirectoryMoveSource(ctx, key)
	}
	return nil
}

func (s *Storage) copyTrashObject(ctx context.Context, item storage.MoveObject, id string) error {
	err := s.CopyMove(ctx, item.Source, item.Revision, item.Destination, "", id, false)
	if !errors.Is(err, storage.ErrNativeMoveUnsupported) {
		return err
	}
	body, err := os.CreateTemp("", "freesync-restore-*")
	if err != nil {
		return err
	}
	defer os.Remove(body.Name())
	defer body.Close()
	return s.StageCopyMove(ctx, item, id, false, body)
}
