package storage

import (
	"errors"
	"time"
)

type Object struct {
	Key          string
	Size         int64
	LastModified time.Time
	Created      *time.Time `json:",omitempty"`
}

var ErrDirectoryNotEmpty = errors.New("directory not empty")
