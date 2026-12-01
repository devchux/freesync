package managed

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
)

func (c *Client) BeginWriteSession(ctx context.Context, path, revision string) (string, error) {
	response, err := c.Request(ctx, http.MethodPost, "write-session", url.Values{
		"path": {path}, "revision": {revision},
	}, nil)
	if err != nil {
		return "", err
	}
	defer response.Close()
	var id string
	err = json.NewDecoder(response).Decode(&id)
	return id, err
}

func (c *Client) StageWriteSession(ctx context.Context, path, id string, sequence, offset int64, data []byte) error {
	response, err := c.Request(ctx, http.MethodPut, "write-session", url.Values{
		"path": {path}, "session": {id}, "sequence": {strconv.FormatInt(sequence, 10)}, "offset": {strconv.FormatInt(offset, 10)},
	}, bytes.NewReader(data))
	if err != nil {
		return err
	}
	return response.Close()
}

func (c *Client) ReadWriteSession(ctx context.Context, path, id string, offset int64, data []byte) (int, error) {
	response, err := c.Request(ctx, http.MethodGet, "write-session", url.Values{
		"path": {path}, "session": {id}, "offset": {strconv.FormatInt(offset, 10)}, "size": {strconv.Itoa(len(data))},
	}, nil)
	if err != nil {
		return 0, err
	}
	defer response.Close()
	return io.ReadFull(response, data)
}

func (c *Client) PublishWriteSession(ctx context.Context, path, id string, sequence int64) (string, error) {
	response, err := c.Request(ctx, http.MethodPost, "write-session", url.Values{
		"path": {path}, "session": {id}, "sequence": {strconv.FormatInt(sequence, 10)},
	}, nil)
	if err != nil {
		return "", err
	}
	defer response.Close()
	var revision string
	err = json.NewDecoder(response).Decode(&revision)
	return revision, err
}
