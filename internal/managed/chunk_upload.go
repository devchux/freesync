package managed

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"strings"

	"github.com/devchux/freesync/internal/chunks"
	"github.com/devchux/freesync/internal/database"
	"github.com/devchux/freesync/internal/storage"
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

// CommitReplacement scans the snapshot locally and sends each missing chunk
// once. The server publishes the manifest only after verifying the payload.
func (c *Client) CommitReplacement(ctx context.Context, key, revision, id string, body io.ReadSeeker, progress func(int64, int64)) error {
	size, err := rewindUpload(body)
	if err != nil {
		return err
	}
	if !c.chunkUpload || size <= chunks.BlockSize {
		return c.commitFullBody(ctx, key, revision, id, body, size, progress)
	}
	var offsets []int64
	var end int64
	manifest, err := chunks.BuildFastCDC(body, func(chunk chunks.Chunk, _ []byte) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		offsets = append(offsets, end)
		end += chunk.Size
		return nil
	})
	if err != nil {
		return err
	}
	data, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	if len(data) > maxManifestSize {
		return storage.ErrUploadTooLarge
	}
	header := binary.BigEndian.AppendUint32(nil, uint32(len(data)))
	header = append(header, data...)
	params := url.Values{"path": {key}, "revision": {revision}, "commit": {id}}
	response, err := c.Request(ctx, http.MethodPost, "chunk-plan", params, bytes.NewReader(header))
	if err != nil {
		return err
	}
	var plan chunkPlan
	err = json.NewDecoder(io.LimitReader(response, maxManifestSize)).Decode(&plan)
	response.Close()
	if err != nil || plan.Committed {
		return err
	}
	readerAt, ok := body.(io.ReaderAt)
	if !ok {
		readerAt = seekReaderAt{body}
	}
	var readers []io.Reader
	var total int64
	previous := -1
	for _, i := range plan.Missing {
		if i <= previous || i >= len(offsets) {
			return errors.New("invalid managed upload plan")
		}
		length := manifest.Chunks[i].Size
		readers = append(readers, io.NewSectionReader(readerAt, offsets[i], length))
		total += length
		previous = i
	}
	payload := countUpload(io.MultiReader(readers...), total, progress)
	response, err = c.Request(ctx, http.MethodPost, "file", params, io.MultiReader(bytes.NewReader(header), payload))
	if err != nil {
		return err
	}
	return response.Close()
}

type seekReaderAt struct{ io.ReadSeeker }

func (r seekReaderAt) ReadAt(data []byte, offset int64) (int, error) {
	if _, err := r.Seek(offset, io.SeekStart); err != nil {
		return 0, err
	}
	return io.ReadFull(r.ReadSeeker, data)
}

func (c *Client) commitFull(ctx context.Context, key, revision, id string, body io.ReadSeeker, progress func(int64, int64)) error {
	size, err := rewindUpload(body)
	if err != nil {
		return err
	}
	return c.commitFullBody(ctx, key, revision, id, body, size, progress)
}

func rewindUpload(body io.ReadSeeker) (int64, error) {
	size, err := body.Seek(0, io.SeekEnd)
	if err != nil {
		return 0, err
	}
	_, err = body.Seek(0, io.SeekStart)
	return size, err
}

func (c *Client) commitFullBody(ctx context.Context, key, revision, id string, body io.Reader, size int64, progress func(int64, int64)) error {
	response, err := c.Request(ctx, http.MethodPut, "file", url.Values{"path": {key}, "revision": {revision}, "commit": {id}}, countUpload(body, size, progress))
	if err != nil {
		return err
	}
	return response.Close()
}

type uploadCounter struct {
	body     io.Reader
	progress func(int64, int64)
	sent     int64
	total    int64
}

func countUpload(body io.Reader, total int64, progress func(int64, int64)) io.Reader {
	if progress == nil {
		return body
	}
	progress(0, total)
	return &uploadCounter{body: body, total: total, progress: progress}
}

func (r *uploadCounter) Read(data []byte) (int, error) {
	n, err := r.body.Read(data)
	if n > 0 {
		r.sent += int64(n)
		r.progress(r.sent, r.total)
	}
	return n, err
}
