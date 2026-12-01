//go:build (darwin && macfuse && cgo) || (linux && fuse3 && cgo) || (windows && winfsp && !cgo)

package drive

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"
	"testing"

	"github.com/devchux/freesync/internal/chunks"
	"github.com/devchux/freesync/internal/service"
	"github.com/devchux/freesync/internal/storage"
	"github.com/winfsp/cgofuse/fuse"
)

func (r *testRemote) Stat(_ context.Context, key string) (storage.FileInfo, error) {
	file, exists := r.files[key]
	if !exists {
		return storage.FileInfo{}, fs.ErrNotExist
	}
	return storage.FileInfo{Object: storage.Object{Key: key, Size: int64(len(file.body))}, Revision: file.revision}, nil
}

func (r *testRemote) ReadDir(ctx context.Context, dir string) ([]service.DriveEntry, error) {
	var entries []service.DriveEntry
	for key := range r.files {
		if parentKey(key) == dir {
			file, err := r.Stat(ctx, key)
			if err != nil {
				return nil, err
			}
			entries = append(entries, service.DriveEntry{Name: key, File: file.Object})
		}
	}
	return entries, nil
}

func (r *testRemote) ReadRange(_ context.Context, file storage.FileInfo, offset int64, buffer []byte) (int, error) {
	n, err := strings.NewReader(r.files[file.Key].body).ReadAt(buffer, offset)
	if err == io.EOF {
		err = nil
	}
	return n, err
}

func TestFilesystemSaveRenameDelete(t *testing.T) {
	ctx := context.Background()
	remote := &testRemote{files: map[string]testObject{"report": {body: "old data", revision: "original"}}}
	queue, err := openTestQueue(t.TempDir(), remote)
	if err != nil {
		t.Fatal(err)
	}
	defer queue.close()
	mount := &filesystem{store: remote, queue: queue, open: make(map[uint64]*openFile), writers: make(map[string]*openFile)}

	code, handle := mount.Create("/.report.tmp", fuse.O_WRONLY|fuse.O_EXCL, 0o600)
	if code != 0 {
		t.Fatalf("create returned %d", code)
	}
	if got := mount.Write("/.report.tmp", []byte("new"), 0, handle); got != 3 {
		t.Fatalf("write returned %d", got)
	}
	if got := mount.Fsync("/.report.tmp", false, handle); got != 0 {
		t.Fatalf("fsync returned %d", got)
	}
	queue.drain(ctx)
	if remote.commits != 0 {
		t.Fatal("upload began while the editor still had the file open")
	}
	if got := mount.Write("/.report.tmp", []byte(" data"), 3, handle); got != 5 {
		t.Fatalf("write after fsync returned %d", got)
	}
	if got := mount.Release("/.report.tmp", handle); got != 0 {
		t.Fatalf("release returned %d", got)
	}
	queue.drain(ctx)
	if remote.commits != 0 {
		t.Fatal("new file uploaded before the editor had a chance to rename it")
	}
	if got := mount.Rename("/.report.tmp", "/report"); got != 0 {
		t.Fatalf("rename returned %d", got)
	}

	code, handle = mount.Open("/report", fuse.O_RDONLY)
	if code != 0 {
		t.Fatalf("open queued file returned %d", code)
	}
	buffer := make([]byte, 8)
	if got := mount.Read("/report", buffer, 0, handle); got != len(buffer) || string(buffer) != "new data" {
		t.Fatalf("read queued file returned %d, %q", got, buffer)
	}
	mount.Release("/report", handle)
	queue.drain(ctx)
	if got := remote.files["report"].body; got != "new data" {
		t.Fatalf("uploaded report = %q", got)
	}
	if _, ok := remote.files[".report.tmp"]; ok {
		t.Fatal("temporary editor file was uploaded")
	}

	if got := mount.Unlink("/report"); got != 0 {
		t.Fatalf("unlink returned %d", got)
	}
	if _, err := mount.lookup(ctx, "/report"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("queued deletion visible in drive: %v", err)
	}
	queue.drain(ctx)
	if _, ok := remote.files["report"]; ok {
		t.Fatal("remote report was not deleted")
	}
}

func TestFilesystemFailedWriteDoesNotQueueDraft(t *testing.T) {
	remote := &testRemote{files: make(map[string]testObject)}
	queue, err := openTestQueue(t.TempDir(), remote)
	if err != nil {
		t.Fatal(err)
	}
	defer queue.close()
	mount := &filesystem{store: remote, queue: queue, open: make(map[uint64]*openFile), writers: make(map[string]*openFile)}
	code, handle := mount.Create("/file", fuse.O_WRONLY|fuse.O_EXCL, 0o600)
	if code != 0 {
		t.Fatalf("create returned %d", code)
	}
	if got := mount.Write("/file", []byte("prefix"), 0, handle); got != 6 {
		t.Fatalf("first write returned %d", got)
	}

	// Make the next write fail while leaving the draft on disk.
	draft := mount.handle(handle)
	if err := draft.local.Close(); err != nil {
		t.Fatal(err)
	}
	draft.local, err = os.Open(draft.local.Name())
	if err != nil {
		t.Fatal(err)
	}
	if got := mount.Write("/file", []byte("suffix"), 6, handle); got >= 0 {
		t.Fatalf("second write returned %d", got)
	}
	if got := mount.Release("/file", handle); got >= 0 {
		t.Fatalf("release returned %d", got)
	}
	queue.drain(context.Background())
	if remote.commits != 0 {
		t.Fatal("incomplete draft was uploaded")
	}
}

func TestFilesystemStatfsReportsSpoolCapacity(t *testing.T) {
	dir := t.TempDir()
	mount := &filesystem{queue: &writeQueue{dir: dir}}
	var stats fuse.Statfs_t
	if got := mount.Statfs("/", &stats); got != 0 {
		t.Fatalf("statfs returned %d", got)
	}
	total, _, err := spoolSpace(dir)
	if err != nil {
		t.Fatal(err)
	}
	if stats.Frsize == 0 || stats.Blocks == 0 || stats.Blocks != total/stats.Frsize ||
		stats.Bavail > stats.Blocks/2 || stats.Bavail != stats.Bfree {
		t.Fatalf("unexpected spool capacity: %+v, total bytes %d", stats, total)
	}
}

type testPatchRemote struct {
	*testRemote
	readBytes int
	patch     chunks.Patch
}

func (*testPatchRemote) PatchSupported() bool { return true }

func (r *testPatchRemote) ReadRange(ctx context.Context, file storage.FileInfo, offset int64, buffer []byte) (int, error) {
	n, err := r.testRemote.ReadRange(ctx, file, offset, buffer)
	r.readBytes += n
	return n, err
}

func (r *testPatchRemote) CommitPatch(_ context.Context, key, revision, _ string, patch chunks.Patch) error {
	if r.files[key].revision != revision {
		return storage.ErrFileChanged
	}
	r.patch = patch
	return nil
}

func TestFilesystemManagedPatchSurvivesRemount(t *testing.T) {
	ctx := t.Context()
	remote := &testPatchRemote{testRemote: &testRemote{
		files: map[string]testObject{"report": {body: "abcdefghij", revision: "original"}},
	}}
	dir := t.TempDir()
	queue, err := openTestQueue(dir, remote)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if queue != nil {
			queue.close()
		}
	}()
	mount := &filesystem{store: remote, queue: queue, open: make(map[uint64]*openFile), writers: make(map[string]*openFile)}
	code, handle := mount.Open("/report", fuse.O_RDWR)
	if code != 0 {
		t.Fatalf("open for edit returned %d", code)
	}
	if remote.readBytes != 0 {
		t.Fatalf("open fetched %d bytes", remote.readBytes)
	}
	if n := mount.Write("/report", []byte("X"), 1, handle); n != 1 {
		t.Fatalf("edit returned %d", n)
	}
	if code := mount.Truncate("/report", 4, handle); code != 0 {
		t.Fatalf("truncate returned %d", code)
	}
	if n := mount.Write("/report", []byte("Y"), 5, handle); n != 1 {
		t.Fatalf("extension returned %d", n)
	}
	if code := mount.Release("/report", handle); code != 0 {
		t.Fatalf("release returned %d", code)
	}
	if remote.readBytes != 0 {
		t.Fatalf("save fetched %d bytes", remote.readBytes)
	}
	queue.close()
	queue, err = openTestQueue(dir, remote)
	if err != nil {
		t.Fatal(err)
	}
	mount.queue = queue
	code, handle = mount.Open("/report", fuse.O_RDONLY)
	if code != 0 {
		t.Fatalf("open after remount returned %d", code)
	}
	buffer := make([]byte, 6)
	if n := mount.Read("/report", buffer, 0, handle); n != 6 || string(buffer) != "aXcd\x00Y" {
		t.Fatalf("queued read returned %d, %q", n, buffer)
	}
	mount.Release("/report", handle)
	queue.drain(ctx)
	if remote.commits != 0 || remote.patch.Size != 6 || remote.patch.Preserved != 4 || len(remote.patch.Edits) != 2 {
		t.Fatalf("full commits %d, patch %+v", remote.commits, remote.patch)
	}
	if remote.patch.Edits[0].Offset != 1 || string(remote.patch.Edits[0].Data) != "X" ||
		remote.patch.Edits[1].Offset != 5 || string(remote.patch.Edits[1].Data) != "Y" {
		t.Fatalf("incorrect patch edits: %+v", remote.patch.Edits)
	}
}
