package storage

import "context"

type uploadCheckpointKey struct{}

type uploadCheckpoint struct {
	id   string
	save func(string) error
}

// WithUploadCheckpoint lets a durable write queue persist the provider upload ID
// before any parts are sent. Confirmed parts are recovered from the provider.
func WithUploadCheckpoint(ctx context.Context, id string, save func(string) error) context.Context {
	return context.WithValue(ctx, uploadCheckpointKey{}, uploadCheckpoint{id: id, save: save})
}
