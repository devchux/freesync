package service

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/devchux/freesync/internal/storage"
)

type DriveEntry struct {
	Name      string
	Directory bool
	File      storage.Object
}

// ReadDir lists the immediate children of a slash-separated remote directory.
func (s *Storage) ReadDir(ctx context.Context, directory string) ([]DriveEntry, error) {
	if backend, ok := s.backend.(*storage.SFTP); ok {
		objects, err := backend.ListDirectory(ctx, directory)
		return DriveEntries("", objects), err
	}
	prefix := directory
	if prefix != "" {
		prefix += "/"
	}
	switch backend := s.backend.(type) {
	case *storage.S3:
		objects, err := backend.ListDirectory(ctx, prefix)
		return DriveEntries(prefix, objects), err
	case *storage.AzureBlob:
		objects, err := backend.ListDirectory(ctx, prefix)
		return DriveEntries(prefix, objects), err
	}
	objects, err := s.List(ctx, prefix)
	if err != nil {
		return nil, err
	}
	if backend, ok := s.backend.(*storage.Cloudinary); ok {
		// Preserve public-ID browsing even when the folder API is unavailable.
		if folders, err := backend.ListFolders(ctx, directory); err == nil {
			objects = append(objects, folders...)
		}
	}
	return DriveEntries(prefix, objects), nil
}

// DriveEntries returns the immediate children under a slash-terminated prefix.
func DriveEntries(prefix string, objects []storage.Object) []DriveEntry {
	children := make(map[string]DriveEntry)
	for _, object := range objects {
		key, ok := strings.CutPrefix(object.Key, prefix)
		if !ok {
			continue
		}
		name, _, isDir := strings.Cut(key, "/")
		if name == "" || name == "." || name == ".." || strings.ContainsRune(name, 0) || !utf8.ValidString(name) {
			continue
		}
		if !children[name].Directory {
			children[name] = DriveEntry{Name: name, Directory: isDir, File: object}
		}
	}
	entries := make([]DriveEntry, 0, len(children))
	for _, entry := range children {
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	return entries
}

// DirectoryInfo resolves timestamps hidden by delimiter-based listings.
func (s *Storage) DirectoryInfo(ctx context.Context, prefix string) (storage.FileInfo, error) {
	switch backend := s.backend.(type) {
	case *storage.S3:
		return backend.DirectoryInfo(ctx, prefix)
	case *storage.AzureBlob:
		info, err := backend.Stat(ctx, prefix)
		if errors.Is(err, fs.ErrNotExist) {
			return storage.FileInfo{}, nil
		}
		return info, err
	default:
		return storage.FileInfo{}, nil
	}
}

func (s *Storage) Stat(ctx context.Context, key string) (storage.FileInfo, error) {
	return s.backend.Stat(ctx, key)
}

// ReadRange limits a filesystem read to the bytes available before EOF.
func (s *Storage) ReadRange(ctx context.Context, file storage.FileInfo, offset int64, buffer []byte) (int, error) {
	if offset < 0 || file.Size < 0 {
		return 0, errors.New("invalid file offset or size")
	}
	if offset >= file.Size || len(buffer) == 0 {
		return 0, nil
	}
	if remaining := file.Size - offset; remaining < int64(len(buffer)) {
		buffer = buffer[:remaining]
	}
	return s.backend.ReadRange(ctx, file, offset, buffer)
}

// RangeDownloads reports whether ordinary downloads can rely on byte ranges.
func (s *Storage) RangeDownloads() bool {
	_, cloudinary := s.backend.(*storage.Cloudinary)
	return !cloudinary
}

func (s *Storage) Open(ctx context.Context, key string) (io.ReadCloser, error) {
	if backend, ok := s.backend.(interface {
		Get(context.Context, string) (io.ReadCloser, error)
	}); ok {
		return backend.Get(ctx, key)
	}
	return nil, errors.New("streaming is unavailable for this storage backend")
}

// SymlinkMetadataInStat reports whether directory listings need a metadata lookup to identify links.
func (s *Storage) SymlinkMetadataInStat() bool {
	return s.WritableMount()
}
