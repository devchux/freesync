package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"

	"github.com/devchux/freesync/internal/chunks"
	"github.com/devchux/freesync/internal/storage"
)

type conditionalWriter interface {
	PutIfUnchanged(context.Context, string, string, string, io.ReadSeeker) error
}

// Storage manages objects through one configured provider.
// New creates an object and returns ErrObjectExists if its key is already present.
func (s *Storage) New(ctx context.Context, key string, body io.ReadSeeker) error {
	return s.write(ctx, key, body, false)
}

// Update replaces an object and returns ErrObjectNotFound if its key is absent.
func (s *Storage) Update(ctx context.Context, key string, body io.ReadSeeker) error {
	return s.write(ctx, key, body, true)
}

// Providers with conditional writes enforce the precondition at commit. The
// compatibility path for other providers serializes checks within this instance.
func (s *Storage) write(ctx context.Context, key string, body io.ReadSeeker, replace bool) error {
	if strings.TrimSpace(key) == "" {
		return errors.New("storage key is required")
	}
	if body == nil {
		return errors.New("storage object body is required")
	}
	lock := s.keyLock(key)
	lock.Lock()
	defer lock.Unlock()

	if err := ctx.Err(); err != nil {
		return err
	}
	if backend, ok := s.backend.(*storage.SFTP); ok && !replace {
		err := backend.PutNew(ctx, key, body)
		if errors.Is(err, storage.ErrFileChanged) {
			return fmt.Errorf("%w: %q", ErrObjectExists, key)
		}
		return err
	}
	if writer, ok := s.backend.(conditionalWriter); ok {
		return s.writeConditional(ctx, writer, key, body, replace)
	}
	objects, err := s.backend.List(ctx, key)
	if err != nil {
		return fmt.Errorf("check storage object %q: %w", key, err)
	}
	exists := false
	for _, object := range objects {
		if object.Key == key {
			exists = true
			break
		}
	}
	switch {
	case exists && !replace:
		return fmt.Errorf("%w: %q", ErrObjectExists, key)
	case !exists && replace:
		return fmt.Errorf("%w: %q", ErrObjectNotFound, key)
	default:
		if backend, ok := s.backend.(*storage.Cloudinary); ok && !replace {
			return backend.PutNew(ctx, key, body)
		}
		return s.backend.Put(ctx, key, body)
	}
}

func (s *Storage) writeConditional(ctx context.Context, writer conditionalWriter, key string, body io.ReadSeeker, replace bool) error {
	var revision string
	if replace {
		file, err := s.backend.Stat(ctx, key)
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("%w: %q", ErrObjectNotFound, key)
		}
		if err != nil {
			return fmt.Errorf("check storage object %q: %w", key, err)
		}
		if file.Revision == "" || file.Revision == "*" {
			return fmt.Errorf("storage object %q has no usable revision", key)
		}
		revision = file.Revision
	}
	err := writer.PutIfUnchanged(ctx, key, revision, "", body)
	if !replace && errors.Is(err, storage.ErrFileChanged) {
		return fmt.Errorf("%w: %q", ErrObjectExists, key)
	}
	return err
}

// Delete removes an object. An absent object is treated as already deleted.
func (s *Storage) Delete(ctx context.Context, key string) error {
	if strings.TrimSpace(key) == "" {
		return errors.New("storage key is required")
	}
	lock := s.keyLock(key)
	lock.Lock()
	defer lock.Unlock()

	if err := ctx.Err(); err != nil {
		return err
	}
	return s.backend.Delete(ctx, key)
}

type queuedWriter interface {
	conditionalWriter
	DeleteIfUnchanged(context.Context, string, string) error
}

// DirectMountDeletes reports whether mounted deletes can commit to the bucket.
func (s *Storage) DirectMountDeletes() bool {
	_, ok := s.backend.(*storage.S3)
	return ok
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
	if replay {
		if file, err := s.Stat(ctx, destination); err == nil && moveCommitted(file, id) {
			return nil
		}
	}
	mover, ok := s.backend.(copyMover)
	if !ok {
		return storage.ErrNativeMoveUnsupported
	}
	return mover.CopyMove(ctx, source, sourceRevision, destination, revision, id)
}

// StageCopyMove copies an observed revision through a seekable scratch file
// when the provider cannot copy it directly.
func (s *Storage) StageCopyMove(ctx context.Context, item storage.MoveObject, id string, replay bool, body io.ReadWriteSeeker) error {
	if replay {
		destination, err := s.Stat(ctx, item.Destination)
		if err == nil && moveCommitted(destination, id) {
			return nil
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	source, err := s.Stat(ctx, item.Source)
	if errors.Is(err, fs.ErrNotExist) || err == nil && source.Revision != item.Revision {
		return storage.ErrFileChanged
	}
	if err != nil {
		return err
	}
	if source.Symlink {
		id = storage.SymlinkPrefix + id
	}
	if source.Size < 0 {
		return fs.ErrInvalid
	}
	buffer := make([]byte, min(source.Size, 4<<20))
	for offset := int64(0); offset < source.Size; {
		n, err := s.ReadRange(ctx, source, offset, buffer)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrUnexpectedEOF
		}
		if written, err := body.Write(buffer[:n]); err != nil {
			return err
		} else if written != n {
			return io.ErrShortWrite
		}
		offset += int64(n)
	}
	if _, err := body.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return s.CommitWrite(ctx, item.Destination, item.DestinationRevision, id, replay, body)
}

func moveCommitted(file storage.FileInfo, id string) bool {
	return file.CommitID == id || (file.Symlink && file.CommitID == storage.SymlinkPrefix+id)
}

func (s *Storage) FinishCopyMove(ctx context.Context, source, sourceRevision, destination, id string) error {
	if !s.WritableMount() {
		return fs.ErrPermission
	}
	file, err := s.Stat(ctx, destination)
	if errors.Is(err, fs.ErrNotExist) || err == nil && !moveCommitted(file, id) {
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

// CommitBufferedFile conditionally publishes bytes using a provider's existing
// write adapter and resolves the exact revision using its commit receipt.
func (s *Storage) CommitBufferedFile(ctx context.Context, key, revision, id string, body io.ReadSeeker, replay bool) (string, error) {
	if err := s.CommitWrite(ctx, key, revision, id, replay, body); err != nil {
		return "", err
	}
	info, err := s.Stat(ctx, key)
	if errors.Is(err, fs.ErrNotExist) {
		return "", storage.ErrFileChanged
	}
	if err != nil {
		return "", err
	}
	if info.CommitID != id || info.Revision == "" || info.Revision == "*" {
		return "", storage.ErrFileChanged
	}
	return info.Revision, nil
}
