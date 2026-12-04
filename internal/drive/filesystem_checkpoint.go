//go:build (darwin && macfuse && cgo) || (linux && fuse3 && cgo) || (windows && winfsp && !cgo)

package drive

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"time"
)

const checkpointInterval = 15 * time.Second

func (f *filesystem) checkpointWriters() {
	ticker := time.NewTicker(checkpointInterval)
	defer ticker.Stop()
	for {
		select {
		case <-f.commandCtx.Done():
			return
		case <-ticker.C:
			f.checkpointOpenFiles(f.commandCtx)
		}
	}
}

func (f *filesystem) checkpointOpenFiles(ctx context.Context) {
	f.mu.Lock()
	writers := make([]*openFile, 0, len(f.writers))
	for _, writer := range f.writers {
		if writer.edit != nil {
			writers = append(writers, writer)
		}
	}
	f.mu.Unlock()

	for _, file := range writers {
		if ctx.Err() != nil {
			return
		}
		if err := f.checkpointFile(ctx, file); err != nil && !errors.Is(err, context.Canceled) {
			log.Printf("FreeSync could not checkpoint %q: %v", file.info.Key, err)
		}
	}
}

func (f *filesystem) checkpointFile(ctx context.Context, file *openFile) error {
	defer f.reservePaths(file.info.Key)()
	if err := ctx.Err(); err != nil {
		return err
	}
	if f.activeEdit(file.info.Key) != file || !file.edit.dirty || file.edit.checkpointCurrent || file.edit.writeErr != nil {
		return nil
	}
	info, err := file.local.Stat()
	if err != nil {
		return err
	}
	previous := f.queue.findCheckpoint(file.edit.checkpointID)
	start := int64(0)
	canAppend := previous.Body != "" && !file.edit.checkpointUncertain &&
		file.edit.checkpointChangedFrom >= previous.Size && info.Size() >= previous.Size
	if canAppend {
		start = previous.Size
	}
	// Leave room for both the checkpoint's growth and a normal save.
	_, available, err := spoolSpace(f.queue.dir)
	if err != nil {
		return err
	}
	if uint64(info.Size())+uint64(info.Size()-start) > available {
		return errSpoolFull
	}
	var source io.ReaderAt = file.local
	if file.delta != nil {
		source = file.deltaReader(ctx, f.store, info.Size())
	}
	var body *os.File
	if canAppend {
		body, err = os.OpenFile(filepath.Join(f.queue.dir, previous.Body), os.O_WRONLY, 0)
	} else {
		body, err = os.CreateTemp(f.queue.dir, "checkpoint-*")
	}
	if err != nil {
		return err
	}
	err = f.queue.withSpoolSize(body, info.Size(), func() error {
		return copyCheckpoint(ctx, body, source, start, info.Size())
	})
	if canAppend {
		// Never remove or overwrite the recorded prefix. If the machine stops
		// before the journal records the new length, recovery drops the tail.
		if err == nil {
			err = body.Sync()
		}
		err = errors.Join(err, body.Close())
	} else {
		err = f.queue.seal(body, err)
	}
	if err != nil {
		return err
	}
	if file.edit.checkpointID == "" {
		file.edit.checkpointID = rand.Text()
	}
	saved := checkpoint{ID: file.edit.checkpointID, Key: file.info.Key, Revision: file.info.Revision,
		Body: filepath.Base(body.Name()), Size: info.Size(), Saved: time.Now()}
	if err := f.queue.saveCheckpoint(saved); err != nil {
		// A timed-out database write may have recorded the new size. Use a
		// fresh body next time so either length remains recoverable.
		file.edit.checkpointUncertain = true
		return err
	}
	file.edit.checkpointUncertain = false
	file.edit.checkpointCurrent = true
	return nil
}

func (f *filesystem) clearCheckpoint(file *openFile) {
	if file.edit.checkpointID == "" {
		return
	}
	if err := f.queue.deleteCheckpoint(file.edit.checkpointID); err != nil {
		log.Printf("FreeSync could not retire the checkpoint for %q: %v", file.info.Key, err)
		return
	}
	file.edit.checkpointID = ""
	file.edit.checkpointUncertain = false
}

func (e *workingEdit) markChanged(offset int64) {
	if e.checkpointCurrent {
		e.checkpointChangedFrom = offset
	} else {
		e.checkpointChangedFrom = min(e.checkpointChangedFrom, offset)
	}
	e.checkpointCurrent = false
	e.dirty = true
}

func copyCheckpoint(ctx context.Context, body *os.File, source io.ReaderAt, start, size int64) error {
	buffer := make([]byte, min(1<<20, size-start))
	reader := io.NewSectionReader(source, start, size-start)
	for offset := start; offset < size; {
		if err := ctx.Err(); err != nil {
			return err
		}
		n := min(int64(len(buffer)), size-offset)
		if _, err := io.ReadFull(reader, buffer[:n]); err != nil {
			return err
		}
		if _, err := body.WriteAt(buffer[:n], offset); err != nil {
			return err
		}
		offset += n
	}
	return body.Truncate(size)
}
