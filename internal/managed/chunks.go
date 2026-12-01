package managed

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"strings"

	"github.com/devchux/freesync/internal/chunks"
	"github.com/devchux/freesync/internal/service"
	"github.com/devchux/freesync/internal/storage"
)

const (
	chunkRevisionPrefix = "chunk-v1-"
	chunkObjectPrefix   = objectPrefix + "chunks/v1/"
	maxManifestSize     = 64 << 20
)

func chunkKey(chunk chunks.Chunk) string {
	return chunkObjectPrefix + hex.EncodeToString(chunk.Hash[:])
}

func storeChunk(ctx context.Context, contents Contents, chunk chunks.Chunk, data []byte) error {
	err := contents.New(ctx, chunkKey(chunk), bytes.NewReader(data))
	if errors.Is(err, service.ErrObjectExists) || errors.Is(err, fs.ErrExist) {
		return nil
	}
	return err
}

func buildManifest(ctx context.Context, contents Contents, source io.Reader) (chunks.Manifest, error) {
	return chunks.BuildFastCDC(source, func(chunk chunks.Chunk, data []byte) error {
		return storeChunk(ctx, contents, chunk, data)
	})
}

func storeManifest(ctx context.Context, contents Contents, revision string, manifest chunks.Manifest) error {
	data, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	if len(data) > maxManifestSize {
		return fs.ErrInvalid
	}
	return contents.New(ctx, objectPrefix+revision, bytes.NewReader(data))
}

func loadManifest(ctx context.Context, contents Contents, revision string) (chunks.Manifest, error) {
	file, err := contents.Stat(ctx, objectPrefix+revision)
	if err != nil {
		return chunks.Manifest{}, err
	}
	if file.Size <= 0 || file.Size > maxManifestSize {
		return chunks.Manifest{}, errors.New("invalid managed manifest length")
	}
	data := make([]byte, file.Size)
	for offset := 0; offset < len(data); {
		part := data[offset : offset+min(len(data)-offset, 1<<20)]
		n, err := contents.ReadRange(ctx, file, int64(offset), part)
		if err != nil {
			return chunks.Manifest{}, err
		}
		if n != len(part) {
			return chunks.Manifest{}, io.ErrUnexpectedEOF
		}
		offset += n
	}
	var manifest chunks.Manifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return chunks.Manifest{}, err
	}
	if err := validateManifest(manifest); err != nil {
		return chunks.Manifest{}, err
	}
	return manifest, nil
}

func readObject(ctx context.Context, contents Contents, key string, offset int64, buffer []byte) error {
	file, err := contents.Stat(ctx, key)
	if err != nil {
		return err
	}
	n, err := contents.ReadRange(ctx, file, offset, buffer)
	if err == nil && n != len(buffer) {
		return io.ErrUnexpectedEOF
	}
	return err
}

func revisionReader(ctx context.Context, contents Contents, revision string) (io.ReaderAt, error) {
	if !strings.HasPrefix(revision, chunkRevisionPrefix) {
		return readAtFunc(func(buffer []byte, offset int64) (int, error) {
			if err := readObject(ctx, contents, objectPrefix+revision, offset, buffer); err != nil {
				return 0, err
			}
			return len(buffer), nil
		}), nil
	}
	manifest, err := loadManifest(ctx, contents, revision)
	if err != nil {
		return nil, err
	}
	return readAtFunc(manifest.Reader(func(chunk chunks.Chunk, within int64, part []byte) error {
		return readObject(ctx, contents, chunkKey(chunk), within, part)
	})), nil
}

type readAtFunc func([]byte, int64) (int, error)

func (read readAtFunc) ReadAt(buffer []byte, offset int64) (int, error) {
	return read(buffer, offset)
}

// reclaimChunks runs under the same write lock as publication. It first
// resolves every live manifest and only then removes unreferenced chunks.
func (s *Server) reclaimChunks(ctx context.Context) error {
	lister, ok := s.Contents.(interface {
		List(context.Context, string) ([]storage.Object, error)
	})
	if !ok {
		return nil
	}
	objects, err := lister.List(ctx, chunkObjectPrefix)
	if err != nil || len(objects) == 0 {
		return err
	}
	q := s.queries()
	files, err := q.AllManagedFiles(ctx)
	if err != nil {
		return err
	}
	versions, err := q.AllManagedVersions(ctx)
	if err != nil {
		return err
	}
	revisions := make(map[string]struct{})
	for _, file := range files {
		revisions[file.Revision] = struct{}{}
	}
	for _, version := range versions {
		revisions[version.Revision] = struct{}{}
	}
	live := make(map[string]struct{})
	for revision := range revisions {
		if !strings.HasPrefix(revision, chunkRevisionPrefix) {
			continue
		}
		manifest, err := loadManifest(ctx, s.Contents, revision)
		if err != nil {
			return err
		}
		for _, chunk := range manifest.Chunks {
			live[chunkKey(chunk)] = struct{}{}
		}
	}
	for _, object := range objects {
		if !strings.HasPrefix(object.Key, chunkObjectPrefix) {
			continue
		}
		if _, referenced := live[object.Key]; !referenced {
			if err := s.Contents.Delete(ctx, object.Key); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}
