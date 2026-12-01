//go:build (darwin && macfuse && cgo) || (linux && fuse3 && cgo) || (windows && winfsp && !cgo)

package drive

import (
	"context"
	"io"
	"io/fs"
	"math"
	"path"
	"sync/atomic"
	"time"

	"github.com/devchux/freesync/internal/service"
	"github.com/devchux/freesync/internal/storage"
	"github.com/winfsp/cgofuse/fuse"
)

type cloudWriteRemote interface {
	BeginWriteSession(context.Context, string, string) (string, error)
	StageWriteSession(context.Context, string, string, int64, int64, []byte) error
	ReadWriteSession(context.Context, string, string, int64, []byte) (int, error)
	PublishWriteSession(context.Context, string, string, int64) (string, error)
}

const cloudBlockSize = 1 << 20

// Mutations serialize session operations. Attributes are also read by lookup
// and readdir, which may run concurrently with an upload.
type cloudEdit struct {
	info              storage.FileInfo
	attributes        atomic.Pointer[storage.Object]
	session           string
	sequence          int64
	dirty, appendMode bool
}

func (f *filesystem) writable() bool { return f.queue != nil || f.cloud != nil }

func (e *cloudEdit) entry() service.DriveEntry {
	object := *e.attributes.Load()
	return service.DriveEntry{Name: path.Base(object.Key), File: object}
}

func (f *filesystem) beginCloudEdit(name, key string, flags int, create bool) (int, uint64) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	info, missing, err := f.editInfo(ctx, name, key, create, flags)
	if err != nil {
		return fileStatus(err), 0
	}
	edit := &cloudEdit{info: info, dirty: missing, appendMode: flags&fuse.O_APPEND != 0}
	object := info.Object
	if missing {
		object.LastModified = time.Now()
	}
	edit.attributes.Store(&object)
	if err := f.startCloudSession(ctx, edit); err != nil {
		return fileStatus(err), 0
	}
	if flags&fuse.O_TRUNC != 0 && !missing {
		if err := f.truncateCloud(edit, 0); err != nil {
			return fileStatus(err), 0
		}
	}
	return 0, f.addHandle(&openFile{info: info, cloud: edit, cloudWriter: true})
}

func (f *filesystem) startCloudSession(ctx context.Context, edit *cloudEdit) error {
	if edit.session != "" {
		return nil
	}
	id, err := f.cloud.BeginWriteSession(ctx, edit.info.Key, edit.info.Revision)
	if err != nil {
		return err
	}
	edit.session, edit.sequence = id, 0
	return nil
}

func (f *filesystem) stageCloud(ctx context.Context, edit *cloudEdit, offset int64, data []byte) error {
	if err := f.startCloudSession(ctx, edit); err != nil {
		return err
	}
	if err := f.cloud.StageWriteSession(ctx, edit.info.Key, edit.session, edit.sequence, offset, data); err != nil {
		return err
	}
	edit.sequence++
	edit.dirty = true
	object := *edit.attributes.Load()
	object.Size = offset
	if len(data) != 0 {
		object.Size = max(edit.attributes.Load().Size, offset+int64(len(data)))
	}
	object.LastModified = time.Now()
	edit.attributes.Store(&object)
	return nil
}

func (f *filesystem) truncateCloud(edit *cloudEdit, size int64) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return f.stageCloud(ctx, edit, size, nil)
}

func (f *filesystem) writeCloud(edit *cloudEdit, data []byte, offset int64) int {
	if edit.appendMode {
		offset = edit.attributes.Load().Size
	}
	if offset < 0 || offset > math.MaxInt64-int64(len(data)) {
		return -fuse.EINVAL
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	written := 0
	for written < len(data) {
		part := data[written:min(len(data), written+cloudBlockSize)]
		if err := f.stageCloud(ctx, edit, offset+int64(written), part); err != nil {
			if written != 0 {
				return written
			}
			return fileStatus(err)
		}
		written += len(part)
	}
	return written
}

func (f *filesystem) readCloud(edit *cloudEdit, data []byte, offset int64) int {
	if offset < 0 {
		return -fuse.EINVAL
	}
	size := edit.attributes.Load().Size
	if offset >= size {
		return 0
	}
	data = data[:min(int64(len(data)), size-offset)]
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	total := 0
	for total < len(data) {
		part := data[total:min(len(data), total+cloudBlockSize)]
		var n int
		var err error
		if edit.dirty {
			n, err = f.cloud.ReadWriteSession(ctx, edit.info.Key, edit.session, offset+int64(total), part)
		} else {
			n, err = f.store.ReadRange(ctx, edit.info, offset+int64(total), part)
		}
		if err == nil && n == 0 {
			err = io.ErrUnexpectedEOF
		}
		if err != nil {
			if total != 0 {
				return total
			}
			return fileStatus(err)
		}
		total += n
	}
	return total
}

func (f *filesystem) publishCloud(edit *cloudEdit) error {
	if !edit.dirty {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	revision, err := f.cloud.PublishWriteSession(ctx, edit.info.Key, edit.session, edit.sequence)
	if err != nil {
		return err
	}
	if revision == "" {
		return fs.ErrInvalid
	}
	edit.info.Object = *edit.attributes.Load()
	edit.info.Revision = revision
	edit.session, edit.dirty = "", false
	f.invalidateWrite(writeJob{Key: edit.info.Key})
	return nil
}
