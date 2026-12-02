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

	"github.com/devchux/freesync/internal/database"
	"github.com/devchux/freesync/internal/storage"
)

const smallFileLimit = 256 << 10

func (s *Server) commitSmallFile(w http.ResponseWriter, r *http.Request, drive, member, key string) error {
	id, base := r.URL.Query().Get("commit"), r.URL.Query().Get("revision")
	if id == "" || len(id) > 128 {
		return fs.ErrInvalid
	}
	limit := int64(smallFileLimit)
	symlink := r.PathValue("action") == "symlink"
	if symlink {
		limit = storage.MaxSymlinkSize
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil || (symlink && !storage.ValidSymlinkTarget(string(data))) {
		return fs.ErrInvalid
	}
	ctx := r.Context()
	err = s.publish(r, drive, member, key, func(_ database.ManagedFile, reserve func(bool) (string, error)) (string, int64, error) {
		revision, err := reserve(false)
		if err != nil {
			return "", 0, err
		}
		err = s.Contents.New(ctx, objectPrefix+revision, bytes.NewReader(data))
		return revision, int64(len(data)), err
	})
	if err != nil {
		return err
	}
	receipt, err := s.queries().ManagedCommitByID(ctx, drive, member, id)
	if err != nil {
		return err
	}
	if receipt.Path != key || receipt.Base != base || receipt.PublishedRevision == "" ||
		strings.HasPrefix(receipt.PublishedRevision, storage.SymlinkPrefix) != symlink {
		return storage.ErrFileChanged
	}
	return json.NewEncoder(w).Encode(receipt.PublishedRevision)
}

func (c *Client) CommitSmallFile(ctx context.Context, key, revision, id string, data []byte) (string, error) {
	body, err := c.Request(ctx, http.MethodPut, "small-file", url.Values{
		"path": {key}, "revision": {revision}, "commit": {id},
	}, bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	defer body.Close()
	var published string
	err = json.NewDecoder(body).Decode(&published)
	return published, err
}

func (c *Client) CreateSymlink(ctx context.Context, key, id, target string) error {
	return c.CommitSymlink(ctx, key, "", id, []byte(target))
}

// CommitSymlink publishes a staged target using its observed destination revision.
func (c *Client) CommitSymlink(ctx context.Context, key, revision, id string, target []byte) error {
	body, err := c.Request(ctx, http.MethodPut, "symlink", url.Values{
		"path": {key}, "revision": {revision}, "commit": {id},
	}, bytes.NewReader(target))
	if err != nil {
		return err
	}
	return body.Close()
}
