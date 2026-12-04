package storage

import (
	"errors"
	"time"
)

type Object struct {
	Symlink        bool `json:",omitempty"`
	Key            string
	ListedRevision string `json:"-"`
	Size           int64
	LastModified   time.Time
	Created        *time.Time `json:",omitempty"`
}

var ErrDirectoryNotEmpty = errors.New("directory not empty")
