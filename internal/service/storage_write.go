package service

import (
	"context"
	"errors"
	"io"
	"io/fs"

	"github.com/devchux/freesync/internal/chunks"
	"github.com/devchux/freesync/internal/storage"
)

type queuedWriter interface {
	conditionalWriter
	DeleteIfUnchanged(context.Context, string, string) error
}

func (s *Storage) WritableMount() bool {
	_, ok := s.backend.(queuedWriter)
	return ok
}

// CommitWrite applies a staged upload using the revision observed when it was staged.
// A blank revision means the destination must not exist.
func (s *Storage) CommitWrite(ctx context.Context, key, revision, commitID string, replay bool, body io.ReadSeeker) error {
	writer, ok := s.backend.(queuedWriter)
	if !ok || commitID == "" || revision == "*" {
		return errors.New("conditional upload is unavailable")
	}
	if replay && s.hasCommit(ctx, key, commitID) {
		return nil
	}
	err := writer.PutIfUnchanged(ctx, key, revision, commitID, body)
	if errors.Is(err, storage.ErrFileChanged) && s.hasCommit(ctx, key, commitID) {
		return nil
	}
	return err
}

func (s *Storage) hasCommit(ctx context.Context, key, commitID string) bool {
	file, err := s.Stat(ctx, key)
	return err == nil && file.CommitID == commitID
}

func (s *Storage) CommitDelete(ctx context.Context, key, revision string) error {
	writer, ok := s.backend.(queuedWriter)
	if !ok || revision == "" || revision == "*" {
		return errors.New("conditional deletion requires an existing object revision")
	}
	err := writer.DeleteIfUnchanged(ctx, key, revision)
	if errors.Is(err, storage.ErrFileChanged) {
		_, statErr := s.Stat(ctx, key)
		if errors.Is(statErr, fs.ErrNotExist) {
			return nil
		}
	}
	return err
}

// MoveFile uses a provider's atomic move capability when available.
func (s *Storage) MoveFile(ctx context.Context, source storage.FileInfo, destination, revision string) error {
	if backend, ok := s.backend.(interface {
		MoveFile(context.Context, storage.FileInfo, string, string) error
	}); ok {
		return backend.MoveFile(ctx, source, destination, revision)
	}
	return storage.ErrNativeMoveUnsupported
}

type copyMover interface {
	CanCopyMove(int64) bool
	CopyMove(context.Context, string, string, string, string, string) error
}

func (s *Storage) CanCopyMove(size int64) bool {
	mover, ok := s.backend.(copyMover)
	return ok && mover.CanCopyMove(size)
}

func (s *Storage) CopyMove(ctx context.Context, source, sourceRevision, destination, revision, id string, replay bool) error {
	mover, ok := s.backend.(copyMover)
	if !ok {
		return storage.ErrNativeMoveUnsupported
	}
	if replay && s.hasCommit(ctx, destination, id) {
		return nil
	}
	return mover.CopyMove(ctx, source, sourceRevision, destination, revision, id)
}

func (s *Storage) FinishCopyMove(ctx context.Context, source, sourceRevision, destination, id string) error {
	if !s.CanCopyMove(0) {
		return fs.ErrPermission
	}
	file, err := s.Stat(ctx, destination)
	if errors.Is(err, fs.ErrNotExist) || err == nil && file.CommitID != id {
		return storage.ErrFileChanged
	}
	if err != nil {
		return err
	}
	return s.CommitDelete(ctx, source, sourceRevision)
}

type conditionalPatcher interface {
	PatchSupported() bool
	CanPatchSize(int64) bool
	PutPatch(context.Context, string, string, string, chunks.Patch) error
}

func (s *Storage) PatchSupported() bool {
	p, ok := s.backend.(conditionalPatcher)
	return ok && p.PatchSupported()
}

func (s *Storage) CanPatchSize(size int64) bool {
	p, ok := s.backend.(conditionalPatcher)
	return ok && p.CanPatchSize(size)
}

func (s *Storage) CommitPatch(ctx context.Context, key, revision, id string, patch chunks.Patch) error {
	p, ok := s.backend.(conditionalPatcher)
	if !ok || !p.PatchSupported() || id == "" {
		return fs.ErrPermission
	}
	if s.hasCommit(ctx, key, id) {
		return nil
	}
	err := p.PutPatch(ctx, key, revision, id, patch)
	if errors.Is(err, storage.ErrFileChanged) && s.hasCommit(ctx, key, id) {
		return nil
	}
	return err
}
