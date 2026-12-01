package managed

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"strings"

	"github.com/devchux/freesync/internal/chunks"
	"github.com/devchux/freesync/internal/database"
)

const maxPatchBody = 32 << 20

type Patch = chunks.Patch

func (c *Client) CommitPatch(ctx context.Context, key, revision, id string, patch Patch) error {
	return c.CommitPatchWithProgress(ctx, key, revision, id, patch, nil)
}

func (c *Client) CommitPatchWithProgress(ctx context.Context, key, revision, id string, patch Patch, progress func(int64, int64)) error {
	data, err := json.Marshal(patch)
	if err != nil {
		return err
	}
	if len(data) > maxPatchBody {
		return fs.ErrInvalid
	}
	response, err := c.Request(ctx, http.MethodPatch, "file", url.Values{
		"path": {key}, "revision": {revision}, "commit": {id},
	}, countUpload(bytes.NewReader(data), int64(len(data)), progress))
	if err != nil {
		return err
	}
	return response.Close()
}

func (s *Server) patch(r *http.Request, drive, member, key string) error {
	ctx := r.Context()
	return s.publish(r, drive, member, key, func(current database.ManagedFile, reserve func(bool) (string, error)) (string, int64, error) {
		var patch Patch
		decoder := json.NewDecoder(io.LimitReader(r.Body, maxPatchBody+1))
		if err := decoder.Decode(&patch); err != nil || decoder.InputOffset() > maxPatchBody {
			return "", 0, fs.ErrInvalid
		}
		if err := decoder.Decode(new(json.RawMessage)); err != io.EOF {
			return "", 0, fs.ErrInvalid
		}
		if patch.Size < 0 || patch.Preserved < 0 || patch.Preserved > min(patch.Size, current.Size) {
			return "", 0, fs.ErrInvalid
		}
		// Each block has at most 160 JSON bytes in a manifest. Limit the
		// logical size before expanding a sparse patch into chunk references.
		if patch.Size > (maxManifestSize/160)*chunks.BlockSize {
			return "", 0, fs.ErrInvalid
		}
		if err := chunks.ValidateEdits(patch.Size, patch.Edits); err != nil {
			return "", 0, fs.ErrInvalid
		}
		var base chunks.Manifest
		var err error
		if patch.Preserved > 0 {
			if strings.HasPrefix(current.Revision, chunkRevisionPrefix) {
				base, err = loadManifest(ctx, s.Contents, current.Revision)
			} else {
				var reader io.ReaderAt
				reader, err = revisionReader(ctx, s.Contents, current.Revision)
				if err == nil {
					base, err = buildManifest(ctx, s.Contents, io.NewSectionReader(reader, 0, patch.Preserved))
				}
			}
			if err != nil {
				return "", 0, err
			}
		}
		next, err := reserve(true)
		if err != nil {
			return "", 0, err
		}
		manifest, err := base.Rewrite(patch.Size, patch.Preserved, patch.Edits,
			func(chunk chunks.Chunk, offset int64, data []byte) error {
				return readObject(ctx, s.Contents, chunkKey(chunk), offset, data)
			},
			func(chunk chunks.Chunk, data []byte) error {
				return storeChunk(ctx, s.Contents, chunk, data)
			},
		)
		if err != nil {
			return "", 0, err
		}
		return next, patch.Size, storeManifest(ctx, s.Contents, next, manifest)
	})
}
