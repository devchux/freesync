package service

import (
	"context"
	"errors"
	"io/fs"
	"strings"

	"github.com/devchux/freesync/internal/storage"
)

// MakeDirectory creates the conventional zero-byte slash marker.
func (s *Storage) MakeDirectory(ctx context.Context, key string) error {
	return s.makeDirectory(ctx, key, "", false)
}

// CommitDirectory creates a marker under a stable journal ID so a retry can
// distinguish its own marker from one created by another client.
func (s *Storage) CommitDirectory(ctx context.Context, key, id string, replay bool) error {
	return s.makeDirectory(ctx, key, id, replay)
}

func (s *Storage) makeDirectory(ctx context.Context, key, id string, replay bool) error {
	if backend, ok := s.backend.(interface {
		MakeDirectory(context.Context, string) error
	}); ok {
		return backend.MakeDirectory(ctx, key)
	}
	marker := key + "/"
	if replay && s.hasCommit(ctx, marker, id) {
		return nil
	}
	if id != "" {
		if _, err := s.Stat(ctx, key); err == nil {
			return fs.ErrExist
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	objects, err := s.List(ctx, marker)
	if err != nil {
		return err
	}
	if len(objects) != 0 {
		return fs.ErrExist
	}
	writer, ok := s.backend.(queuedWriter)
	if !ok {
		return fs.ErrPermission
	}
	err = writer.PutIfUnchanged(ctx, marker, "", id, strings.NewReader(""))
	if errors.Is(err, storage.ErrFileChanged) {
		if id != "" && s.hasCommit(ctx, marker, id) {
			return nil
		}
		return fs.ErrExist
	}
	return err
}

func (s *Storage) RemoveDirectory(ctx context.Context, key string) error {
	marker := key + "/"
	objects, err := s.List(ctx, marker)
	if err != nil {
		return err
	}
	if len(objects) == 0 {
		return fs.ErrNotExist
	}
	if len(objects) != 1 || objects[0].Key != marker || objects[0].Size != 0 {
		return storage.ErrDirectoryNotEmpty
	}
	if revision := objects[0].ListedRevision; revision != "" && revision != "*" {
		return s.CommitDelete(ctx, marker, revision)
	}
	info, err := s.Stat(ctx, marker)
	if err != nil {
		return err
	}
	if info.Size != 0 {
		return storage.ErrDirectoryNotEmpty
	}
	return s.CommitDelete(ctx, marker, info.Revision)
}

// RemoveBrowserDirectory removes an empty directory or an implicit object prefix.
func (s *Storage) RemoveBrowserDirectory(ctx context.Context, key string) error {
	if backend, ok := s.backend.(interface {
		RemoveBrowserDirectory(context.Context, string) error
	}); ok {
		return backend.RemoveBrowserDirectory(ctx, key)
	}
	err := s.RemoveDirectory(ctx, key)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// DeleteBrowserTree uses a flat prefix listing on backends with batch deletion.
// Other backends use the browser's directory walker.
func (s *Storage) DeleteBrowserTree(ctx context.Context, key string, invalidate func(string)) (bool, error) {
	backend, ok := s.backend.(interface {
		DeleteObjects(context.Context, []storage.Object) error
	})
	if !ok {
		return false, nil
	}
	if key == "." || !fs.ValidPath(key) {
		return true, fs.ErrInvalid
	}
	prefix := key + "/"
	objects, err := s.List(ctx, prefix)
	if err != nil {
		return true, err
	}
	for _, object := range objects {
		if !strings.HasPrefix(object.Key, prefix) {
			return true, fs.ErrInvalid
		}
	}
	for len(objects) > 0 {
		size := min(len(objects), 1000)
		batch := objects[:size]
		err := backend.DeleteObjects(ctx, batch)
		// A failed batch can still have removed some objects.
		for _, object := range batch {
			invalidate(strings.TrimSuffix(object.Key, "/"))
		}
		if err != nil {
			return true, err
		}
		objects = objects[size:]
	}
	return true, nil
}

// PlanDirectoryMove captures an object-store prefix before the first mutation.
func (s *Storage) PlanDirectoryMove(ctx context.Context, source, destination string) ([]storage.MoveObject, error) {
	if !s.WritableMount() {
		return nil, storage.ErrNativeMoveUnsupported
	}
	if _, err := s.Stat(ctx, destination); err == nil {
		return nil, fs.ErrExist
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	dest, err := s.List(ctx, destination+"/")
	if err != nil {
		return nil, err
	}
	var destinationRevision string
	if len(dest) > 0 {
		if len(dest) != 1 || dest[0].Key != destination+"/" || dest[0].Size != 0 {
			return nil, storage.ErrDirectoryNotEmpty
		}
		marker, err := s.Stat(ctx, destination+"/")
		if err != nil {
			return nil, err
		}
		if marker.Revision == "" || marker.Revision == "*" || marker.Size != 0 {
			return nil, storage.ErrFileChanged
		}
		destinationRevision = marker.Revision
	}
	prefix := source + "/"
	objects, err := s.List(ctx, prefix)
	if err != nil {
		return nil, err
	}
	if len(objects) == 0 {
		return nil, fs.ErrNotExist
	}
	plan := make([]storage.MoveObject, 0, len(objects))
	for _, object := range objects {
		suffix, ok := strings.CutPrefix(object.Key, prefix)
		if !ok {
			return nil, fs.ErrInvalid
		}
		revision := object.ListedRevision
		if revision == "" || revision == "*" {
			info, err := s.Stat(ctx, object.Key)
			if err != nil {
				return nil, err
			}
			revision = info.Revision
		}
		if revision == "" || revision == "*" {
			return nil, storage.ErrFileChanged
		}
		item := storage.MoveObject{Source: object.Key, Destination: destination + "/" + suffix, Revision: revision}
		if suffix == "" {
			item.DestinationRevision = destinationRevision
		}
		plan = append(plan, item)
	}
	return plan, nil
}

func (s *Storage) CheckDirectoryMoveSource(ctx context.Context, source string) error {
	objects, err := s.List(ctx, source+"/")
	if err != nil {
		return err
	}
	if len(objects) != 0 {
		return storage.ErrFileChanged
	}
	return nil
}

func (s *Storage) RenameDirectory(ctx context.Context, source, destination string) error {
	if backend, ok := s.backend.(interface {
		RenameDirectory(context.Context, string, string) error
	}); ok {
		return backend.RenameDirectory(ctx, source, destination)
	}
	return storage.ErrNativeMoveUnsupported
}

// DirectoryRevision reads the explicit marker revision, if the directory has one.
func (s *Storage) DirectoryRevision(ctx context.Context, key string) (string, error) {
	info, err := s.Stat(ctx, key+"/")
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	return info.Revision, err
}

// RemoveDirectoryRevision removes an empty directory without replacing a
// marker created or changed since the mount observed it.
func (s *Storage) RemoveDirectoryRevision(ctx context.Context, key, revision string) error {
	marker := key + "/"
	objects, err := s.List(ctx, marker)
	if err != nil || len(objects) == 0 {
		return err
	}
	if len(objects) != 1 || objects[0].Key != marker || objects[0].Size != 0 || revision == "" {
		return storage.ErrFileChanged
	}
	if err := s.CommitDelete(ctx, marker, revision); err != nil {
		return err
	}
	objects, err = s.List(ctx, marker)
	if err == nil && len(objects) != 0 {
		return storage.ErrFileChanged
	}
	return err
}
