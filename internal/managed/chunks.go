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

// chunkSweep caches reference counts for immutable manifests. The server
// rebuilds the index after restart before deleting the first shard.
type chunkSweep struct {
	shard      int
	revisions  map[string][]string
	references map[string]int
}

func (s *Server) reclaimChunks(ctx context.Context) error {
	lister, ok := s.Contents.(interface {
		List(context.Context, string) ([]storage.Object, error)
	})
	if !ok {
		return nil
	}
	// Increment the terminal '-' to get the exclusive upper bound.
	upper := strings.TrimSuffix(chunkRevisionPrefix, "-") + "."
	revisions, err := s.queries().ManagedRevisionRange(ctx, chunkRevisionPrefix, upper)
	if err != nil {
		return err
	}
	live := make(map[string]struct{}, len(revisions))
	for _, revision := range revisions {
		if strings.HasPrefix(revision, chunkRevisionPrefix) {
			live[revision] = struct{}{}
		}
	}
	index := &s.chunkSweep
	if index.revisions == nil {
		index.revisions = make(map[string][]string)
		index.references = make(map[string]int)
	}
	for revision, keys := range index.revisions {
		if _, ok := live[revision]; ok {
			continue
		}
		delete(index.revisions, revision)
		for _, key := range keys {
			index.references[key]--
			if index.references[key] == 0 {
				delete(index.references, key)
			}
		}
	}
	for revision := range live {
		if _, ok := index.revisions[revision]; ok {
			continue
		}
		manifest, err := loadManifest(ctx, s.Contents, revision)
		if err != nil {
			return err
		}
		keys := make([]string, 0, len(manifest.Chunks))
		for _, chunk := range manifest.Chunks {
			key := chunkKey(chunk)
			keys = append(keys, key)
			index.references[key]++
		}
		index.revisions[revision] = keys
	}
	// Partition by the first hexadecimal digit to spread provider listing and
	// deletion across maintenance cycles, including uploads that died mid-stream.
	const shards = "0123456789abcdef"
	prefix := chunkObjectPrefix + shards[index.shard:index.shard+1]
	objects, err := lister.List(ctx, prefix)
	if err != nil {
		return err
	}
	const deleteLimit = 128
	deleted := 0
	for _, object := range objects {
		if !strings.HasPrefix(object.Key, prefix) || index.references[object.Key] != 0 {
			continue
		}
		if deleted == deleteLimit {
			return nil // Continue this shard on the next scheduled pass.
		}
		if err := s.Contents.Delete(ctx, object.Key); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		deleted++
	}
	index.shard = (index.shard + 1) % len(shards)
	return nil
}
