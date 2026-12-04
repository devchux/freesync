package managed

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"strings"

	"github.com/devchux/freesync/internal/chunks"
	"github.com/devchux/freesync/internal/database"
)

type chunkPlan struct {
	Committed bool
	Missing   []int
}

func validateManifest(manifest chunks.Manifest) error {
	remaining := manifest.Size
	lengths := make(map[[sha256.Size]byte]int64)
	for _, chunk := range manifest.Chunks {
		if chunk.Size <= 0 || chunk.Size > min(chunks.MaxChunkSize, remaining) {
			return fs.ErrInvalid
		}
		if size, ok := lengths[chunk.Hash]; ok && size != chunk.Size {
			return fs.ErrInvalid
		}
		lengths[chunk.Hash] = chunk.Size
		remaining -= chunk.Size
	}
	if remaining != 0 {
		return fs.ErrInvalid
	}
	return nil
}

func readUploadManifest(body io.Reader) (chunks.Manifest, error) {
	var manifest chunks.Manifest
	var length uint32
	if err := binary.Read(body, binary.BigEndian, &length); err != nil || length == 0 || length > maxManifestSize {
		return manifest, fs.ErrInvalid
	}
	data := make([]byte, length)
	if _, err := io.ReadFull(body, data); err != nil {
		return manifest, fs.ErrInvalid
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		return manifest, fs.ErrInvalid
	}
	return manifest, validateManifest(manifest)
}

// Reuse only chunks the caller already has access to through this file's
// base revision. A hash by itself grants no access to unrelated files.
func (s *Server) missingChunks(ctx context.Context, base string, manifest chunks.Manifest) ([]int, error) {
	available := make(map[chunks.Chunk]struct{})
	if strings.HasPrefix(base, chunkRevisionPrefix) {
		previous, err := loadManifest(ctx, s.Contents, base)
		if err != nil {
			return nil, err
		}
		for _, chunk := range previous.Chunks {
			available[chunk] = struct{}{}
		}
	}
	var missing []int
	for i, chunk := range manifest.Chunks {
		if _, ok := available[chunk]; !ok {
			missing = append(missing, i)
			available[chunk] = struct{}{}
		}
	}
	return missing, nil
}

func (s *Server) planChunks(w http.ResponseWriter, r *http.Request, drive, member, key string) error {
	ctx := r.Context()
	base, id := r.URL.Query().Get("revision"), r.URL.Query().Get("commit")
	current, committed, err := s.writeBase(ctx, drive, member, key, base, id, false)
	if err != nil {
		return err
	}
	plan := chunkPlan{Committed: committed}
	if !committed {
		manifest, err := readUploadManifest(r.Body)
		if err != nil {
			return err
		}
		plan.Missing, err = s.missingChunks(ctx, current.Revision, manifest)
		if err != nil {
			return err
		}
	}
	return json.NewEncoder(w).Encode(plan)
}

func (s *Server) commitChunks(r *http.Request, drive, member, key string) error {
	ctx := r.Context()
	return s.publish(r, drive, member, key, func(current database.ManagedFile, reserve func(bool) (string, error)) (string, int64, error) {
		manifest, err := readUploadManifest(r.Body)
		if err != nil {
			return "", 0, err
		}
		missing, err := s.missingChunks(ctx, current.Revision, manifest)
		if err != nil {
			return "", 0, err
		}
		var buffer []byte
		for _, i := range missing {
			chunk := manifest.Chunks[i]
			if int64(cap(buffer)) < chunk.Size {
				buffer = make([]byte, chunk.Size)
			}
			data := buffer[:chunk.Size]
			if _, err := io.ReadFull(r.Body, data); err != nil {
				return "", 0, err
			}
			if sha256.Sum256(data) != chunk.Hash {
				return "", 0, fs.ErrInvalid
			}
			if err := storeChunk(ctx, s.Contents, chunk, data); err != nil {
				return "", 0, err
			}
		}
		var extra [1]byte
		if n, err := io.ReadFull(r.Body, extra[:]); n != 0 || err != io.EOF {
			return "", 0, fs.ErrInvalid
		}
		next, err := reserve(true)
		if err != nil {
			return "", 0, err
		}
		return next, manifest.Size, storeManifest(ctx, s.Contents, next, manifest)
	})
}
