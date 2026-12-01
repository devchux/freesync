package storage

import "errors"

// The commit marker lives on the current object. It identifies a completed
// upload after an interrupted response without keeping extra remote copies.
const commitMetadata = "freesync_commit"

var ErrUploadTooLarge = errors.New("file exceeds the provider upload limit")

// ErrNativeMoveUnsupported indicates that the backend made no changes.
var ErrNativeMoveUnsupported = errors.New("native move is unavailable for this storage")

// MoveObject describes an observed object in a directory move.
type MoveObject struct {
	Source      string
	Destination string
	Revision    string
}
