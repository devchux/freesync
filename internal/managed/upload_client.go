package managed

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"

	"github.com/devchux/freesync/internal/chunks"
	"github.com/devchux/freesync/internal/storage"
	"github.com/devchux/freesync/internal/streamio"
)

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
	params := commitParams(key, revision, id)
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
	readerAt := streamio.ReaderAt(body)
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
	response, err := c.Request(ctx, http.MethodPut, "file", commitParams(key, revision, id), countUpload(body, size, progress))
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

func commitParams(key, revision, id string) url.Values {
	return url.Values{"path": {key}, "revision": {revision}, "commit": {id}}
}
