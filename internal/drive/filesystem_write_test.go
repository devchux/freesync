//go:build (darwin && macfuse && cgo) || (linux && fuse3 && cgo) || (windows && winfsp && !cgo)

package drive

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/devchux/freesync/internal/cache"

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
	return storage.FileInfo{Object: storage.Object{Key: key, Size: int64(len(file.body))}, Revision: file.revision, CommitID: file.commitID}, nil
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

func TestFilesystemDirectDeleteCommitsWithoutQueueing(t *testing.T) {
	remote := &testRemote{files: map[string]testObject{"report": {body: "data", revision: "original"}}}
	queue, err := openTestQueue(t.TempDir(), remote)
	if err != nil {
		t.Fatal(err)
	}
	defer queue.close()
	mount := &filesystem{
		store: remote, queue: queue, directDeletes: true,
		directories: cache.New[string, *directoryIndex](time.Minute, 64),
		metadata:    cache.New[string, storage.FileInfo](time.Minute, 64),
	}
	if got := mount.Unlink("/report"); got != 0 {
		t.Fatalf("unlink returned %d", got)
	}
	if _, exists := remote.files["report"]; exists {
		t.Fatal("file still exists in storage after unlink returned")
	}
	if _, pending := queue.pending("report"); pending {
		t.Fatal("direct deletion was queued")
	}
}

func TestDirectDeleteCanEnumerateStoredMacSidecars(t *testing.T) {
	remote := &testRemote{files: map[string]testObject{
		".DS_Store": {body: "metadata", revision: "original"},
		"._file":    {body: "metadata", revision: "original"},
	}}
	queue, err := openTestQueue(t.TempDir(), remote)
	if err != nil {
		t.Fatal(err)
	}
	defer queue.close()
	mount := &filesystem{
		store: remote, queue: queue, directDeletes: true,
		directories: cache.New[string, *directoryIndex](time.Minute, 64),
		metadata:    cache.New[string, storage.FileInfo](time.Minute, 64),
	}
	var children []string
	status := mount.Readdir("/", func(name string, _ *fuse.Stat_t, _ int64) bool {
		if name != "." && name != ".." {
			children = append(children, name)
		}
		return true
	}, 0, 0)
	if status != 0 || len(children) != 2 {
		t.Fatalf("readdir returned %d, children %q", status, children)
	}
	for _, child := range children {
		if status := mount.Unlink("/" + child); status != 0 {
			t.Fatalf("unlink %q returned %d", child, status)
		}
	}
	if len(remote.files) != 0 {
		t.Fatalf("storage still has %d files", len(remote.files))
	}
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

type listingMountRemote struct {
	folderQueueRemote
	listings int
}

func (r *listingMountRemote) ReadDir(ctx context.Context, dir string) ([]service.DriveEntry, error) {
	r.listings++
	return r.testRemote.ReadDir(ctx, dir)
}

func (*listingMountRemote) RemoveDirectory(context.Context, string) error {
	return errors.New("unexpected remote directory removal")
}

func TestFilesystemCreateReusesListingsAndHandsOffDraft(t *testing.T) {
	ctx := context.Background()
	remote := &listingMountRemote{
		folderQueueRemote: folderQueueRemote{testRemote: testRemote{files: make(map[string]testObject)}},
	}
	queue, err := openTestQueue(t.TempDir(), remote)
	if err != nil {
		t.Fatal(err)
	}
	defer queue.close()
	mount := &filesystem{store: remote, queue: queue, open: make(map[uint64]*openFile),
		writers: make(map[string]*openFile), directories: cache.New[string, *directoryIndex](time.Minute, 64)}
	queue.invalidate = mount.invalidateWrite
	queue.committed = mount.commitQueuedWrite

	if _, err := mount.entries(ctx, ""); err != nil {
		t.Fatal(err)
	}

	for _, name := range []string{"/one", "/two"} {
		code, handle := mount.Create(name, fuse.O_WRONLY|fuse.O_EXCL, 0)
		if code != 0 {
			t.Fatalf("create %s returned %d", name, code)
		}
		draft, err := mount.handle(handle).local.Stat()
		if err != nil {
			t.Fatal(err)
		}
		if code := mount.Release(name, handle); code != 0 {
			t.Fatalf("release %s returned %d", name, code)
		}
		job, ok := queue.pending(strings.TrimPrefix(name, "/"))
		if !ok {
			t.Fatalf("missing job for %s", name)
		}
		body, err := os.Stat(filepath.Join(queue.dir, job.Body))
		if err != nil || !os.SameFile(draft, body) {
			t.Fatalf("queue did not take ownership of the draft for %s: %v", name, err)
		}
		if err := queue.process(ctx, job.ID); err != nil {
			t.Fatal(err)
		}
		if entry, err := mount.lookup(ctx, name); err != nil || entry.Name != strings.TrimPrefix(name, "/") {
			t.Fatalf("lookup of committed %s = %+v, %v", name, entry, err)
		}
	}

	if code := mount.Mkdir("/folder", 0); code != 0 {
		t.Fatalf("mkdir returned %d", code)
	}
	code, handle := mount.Create("/folder/child", fuse.O_WRONLY|fuse.O_EXCL, 0)
	if code != 0 {
		t.Fatalf("create inside pending folder returned %d", code)
	}
	if code := mount.Release("/folder/child", handle); code != 0 {
		t.Fatalf("release inside pending folder returned %d", code)
	}
	entries, err := mount.entries(ctx, "folder")
	if err != nil || len(entries) != 1 || entries[0].Name != "child" {
		t.Fatalf("pending directory entries: %v, %v", entries, err)
	}
	if remote.listings != 1 || len(remote.published) != 2 {
		t.Fatalf("after staging the folder, got %d listings and published %v", remote.listings, remote.published)
	}
	queue.drain(ctx)
	if _, err := mount.lookupRecent(ctx, "/missing"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("lookup after publication = %v", err)
	}
	if _, err := mount.entries(ctx, "folder"); err != nil {
		t.Fatal(err)
	}
	if remote.listings != 1 {
		t.Fatalf("listing was reloaded after publication: %d calls", remote.listings)
	}
}

type smallFileListingRemote struct {
	listingMountRemote
	cloudWriteRemote
}

func (*smallFileListingRemote) SmallFileSupported() bool { return true }

func (r *smallFileListingRemote) CommitSmallFile(ctx context.Context, key, revision, id string, body []byte) (string, error) {
	if err := r.CommitWrite(ctx, key, revision, id, false, bytes.NewReader(body)); err != nil {
		return "", err
	}
	return id, nil
}

func TestFilesystemCloudCreateReusesCommittedDirectory(t *testing.T) {
	ctx := context.Background()
	remote := &smallFileListingRemote{}
	remote.files = make(map[string]testObject)
	mount := &filesystem{store: remote, cloud: remote, smallFiles: remote,
		open: make(map[uint64]*openFile), writers: make(map[string]*openFile),
		directories: cache.New[string, *directoryIndex](time.Minute, 64)}
	if _, err := mount.entries(ctx, ""); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"/one", "/two"} {
		code, handle := mount.Create(name, fuse.O_WRONLY|fuse.O_EXCL, 0)
		if code != 0 {
			t.Fatalf("create %s returned %d", name, code)
		}
		if code := mount.Release(name, handle); code != 0 {
			t.Fatalf("release %s returned %d", name, code)
		}
		if _, err := mount.lookup(ctx, name); err != nil {
			t.Fatalf("lookup of committed %s: %v", name, err)
		}
	}
	if remote.listings != 1 || remote.commits != 2 {
		t.Fatalf("got %d listings and %d commits", remote.listings, remote.commits)
	}

	remote.files["conflict"] = testObject{body: "external", revision: "external"}
	code, handle := mount.Create("/conflict", fuse.O_WRONLY|fuse.O_EXCL, 0)
	if code != 0 {
		t.Fatalf("create from cached listing returned %d", code)
	}
	if code := mount.Release("/conflict", handle); code != fileStatus(storage.ErrFileChanged) {
		t.Fatalf("release on conflict returned %d", code)
	}
	entry, err := mount.lookup(ctx, "/conflict")
	if err != nil || entry.File.Size != int64(len("external")) || remote.listings != 2 {
		t.Fatalf("lookup after conflict = %+v, %v with %d listings", entry, err, remote.listings)
	}
}

type lazyEditRemote struct {
	testRemote
	bytesRead int
}

func (r *lazyEditRemote) ReadRange(ctx context.Context, file storage.FileInfo, offset int64, dst []byte) (int, error) {
	n, err := r.testRemote.ReadRange(ctx, file, offset, dst)
	r.bytesRead += n
	return n, err
}

func TestFilesystemDirectEditReadsUnchangedBytesOnDemand(t *testing.T) {
	remote := &lazyEditRemote{
		testRemote: testRemote{files: map[string]testObject{"file": {body: "original", revision: "base"}}},
	}
	queue, err := openTestQueue(t.TempDir(), remote)
	if err != nil {
		t.Fatal(err)
	}
	defer queue.close()
	mount := &filesystem{store: remote, queue: queue, open: make(map[uint64]*openFile), writers: make(map[string]*openFile)}
	code, handle := mount.Open("/file", fuse.O_RDWR)
	if code != 0 || remote.bytesRead != 0 {
		t.Fatalf("open = %d, remote bytes read = %d", code, remote.bytesRead)
	}
	if n := mount.Write("/file", []byte("X"), 1, handle); n != 1 {
		t.Fatalf("write returned %d", n)
	}
	buffer := make([]byte, 3)
	if n := mount.Read("/file", buffer, 0, handle); n != 3 || string(buffer) != "oXi" || remote.bytesRead != 2 {
		t.Fatalf("read = %d, %q, remote bytes read = %d", n, buffer, remote.bytesRead)
	}
	if code := mount.Release("/file", handle); code != 0 {
		t.Fatalf("release returned %d", code)
	}
	queue.drain(context.Background())
	if got := remote.files["file"].body; got != "oXiginal" {
		t.Fatalf("published body = %q", got)
	}
}

type slowRenameRemote struct {
	testRemote
	started   chan struct{}
	resume    chan struct{}
	statStart chan struct{}
	statDone  chan struct{}
}

func (r *slowRenameRemote) Stat(ctx context.Context, key string) (storage.FileInfo, error) {
	if key == "source" {
		close(r.statStart)
		select {
		case <-r.statDone:
		case <-ctx.Done():
			return storage.FileInfo{}, ctx.Err()
		}
	}
	return r.testRemote.Stat(ctx, key)
}

func (r *slowRenameRemote) ReadRange(ctx context.Context, file storage.FileInfo, offset int64, dst []byte) (int, error) {
	close(r.started)
	select {
	case <-r.resume:
	case <-ctx.Done():
		return 0, ctx.Err()
	}
	return r.testRemote.ReadRange(ctx, file, offset, dst)
}

func TestFilesystemRenameMetadataAllowsUnrelatedWrites(t *testing.T) {
	remote := &slowRenameRemote{
		testRemote: testRemote{files: map[string]testObject{"source": {body: "original", revision: "base"}}},
		started:    make(chan struct{}), resume: make(chan struct{}),
		statStart: make(chan struct{}), statDone: make(chan struct{}),
	}
	queue, err := openTestQueue(t.TempDir(), remote)
	if err != nil {
		t.Fatal(err)
	}
	defer queue.close()
	mount := &filesystem{store: remote, queue: queue, open: make(map[uint64]*openFile), writers: make(map[string]*openFile)}
	rename := make(chan int, 1)
	go func() { rename <- mount.Rename("/source", "/destination") }()
	statBlocked := true
	defer func() {
		if statBlocked {
			close(remote.statDone)
		}
		close(remote.resume)
		result := <-rename
		if result != 0 {
			t.Errorf("rename returned %d", result)
		}
	}()
	select {
	case <-remote.statStart:
	case <-time.After(5 * time.Second):
		t.Fatal("rename did not start metadata lookup")
	}
	edit := make(chan int, 1)
	go func() {
		code, handle := mount.Create("/unrelated", fuse.O_WRONLY|fuse.O_EXCL, 0)
		if code == 0 {
			code = mount.Release("/unrelated", handle)
		}
		edit <- code
	}()
	select {
	case code := <-edit:
		if code != 0 {
			t.Fatalf("unrelated create returned %d", code)
		}
	case <-time.After(5 * time.Second):
		t.Error("unrelated create waited for rename metadata lookup")
	}
	close(remote.statDone)
	statBlocked = false
	select {
	case <-remote.started:
	case <-time.After(5 * time.Second):
		t.Fatal("rename did not start staging")
	}
	if _, _, err := queue.beginEdit("destination"); !errors.Is(err, errWritePending) {
		t.Errorf("rename destination reservation: %v", err)
	}
}

type symlinkTestRemote struct{ *testRemote }

func (r symlinkTestRemote) SymlinkMetadataInStat() bool { return true }

func (r symlinkTestRemote) Stat(ctx context.Context, key string) (storage.FileInfo, error) {
	file, err := r.testRemote.Stat(ctx, key)
	file.Symlink = strings.HasPrefix(r.files[key].commitID, storage.SymlinkPrefix)
	return file, err
}

func TestFilesystemSymlink(t *testing.T) {
	remote := symlinkTestRemote{&testRemote{files: make(map[string]testObject)}}
	queue, err := openTestQueue(t.TempDir(), remote)
	if err != nil {
		t.Fatal(err)
	}
	defer queue.close()
	mount := &filesystem{store: remote, queue: queue}
	const name, target = "/debug", "../../debug@4.4.3/node_modules/debug"
	if code := mount.Symlink(target, name); code != 0 {
		t.Fatalf("symlink returned %d", code)
	}
	if code := mount.Symlink("other", name); code != -fuse.EEXIST {
		t.Fatalf("duplicate symlink returned %d", code)
	}
	for _, state := range []string{"queued", "uploaded"} {
		var stat fuse.Stat_t
		if code := mount.Getattr(name, &stat, 0); code != 0 || stat.Mode&fuse.S_IFMT != fuse.S_IFLNK {
			t.Fatalf("%s getattr returned %d, mode %#o", state, code, stat.Mode)
		}
		if code, got := mount.Readlink(name); code != 0 || got != target {
			t.Fatalf("%s readlink returned %d, %q", state, code, got)
		}
		if state == "queued" {
			queue.drain(t.Context())
		}
	}
}

func TestFilesystemSpoolBudgetAndSyncStatus(t *testing.T) {
	remote := &testRemote{files: make(map[string]testObject)}
	queue, err := openTestQueue(t.TempDir(), remote)
	if err != nil {
		t.Fatal(err)
	}
	defer queue.close()
	if err := queue.setSpoolLimit(4); err != nil {
		t.Fatal(err)
	}
	mount := &filesystem{store: remote, queue: queue, open: make(map[uint64]*openFile), writers: make(map[string]*openFile)}
	code, handle := mount.Create("/one", fuse.O_WRONLY|fuse.O_EXCL, 0)
	if code != 0 {
		t.Fatalf("create returned %d", code)
	}
	if got := mount.Write("/one", []byte("1234"), 0, handle); got != 4 {
		t.Fatalf("initial write returned %d", got)
	}
	if got := mount.Write("/one", []byte("5"), 4, handle); got != -fuse.ENOSPC {
		t.Fatalf("write over budget returned %d", got)
	}
	if status := mount.syncStatus(); status.state() != "pending" || status.open != 1 {
		t.Fatalf("open status = %+v", status)
	}
	if code := mount.Release("/one", handle); code != 0 {
		t.Fatalf("release returned %d", code)
	}
	job, ok := queue.pending("one")
	if !ok || queue.budget.used != 4 {
		t.Fatalf("draft handoff: job found %t, reserved %d bytes", ok, queue.budget.used)
	}
	if status := mount.syncStatus(); status.state() != "pending" || status.queued != 1 {
		t.Fatalf("queued status = %+v", status)
	}
	if err := queue.process(t.Context(), job.ID); err != nil {
		t.Fatal(err)
	}
	if status := mount.syncStatus(); status.state() != "synced" || queue.budget.used != 0 {
		t.Fatalf("after commit: status %+v, reserved %d bytes", status, queue.budget.used)
	}
	if got := remote.files["one"].body; got != "1234" {
		t.Fatalf("committed body = %q", got)
	}
}

type replayBufferedRemote struct {
	testRemote
	ids      []string
	replays  []bool
	conflict bool
}

func (r *replayBufferedRemote) CommitBufferedFile(ctx context.Context, key, revision, id string, body io.ReadSeeker, replay bool) (string, error) {
	r.ids = append(r.ids, id)
	r.replays = append(r.replays, replay)
	if r.conflict {
		return "", storage.ErrFileChanged
	}
	if err := r.CommitWrite(ctx, key, revision, id, replay, body); err != nil {
		return "", err
	}
	if len(r.ids) == 1 {
		// The provider committed, but its response never arrived.
		return "", io.ErrUnexpectedEOF
	}
	return id, nil
}

func TestFilesystemBufferedUploadRetriesWithSameCommitID(t *testing.T) {
	remote := &replayBufferedRemote{testRemote: testRemote{files: make(map[string]testObject)}}
	queue, err := openTestQueue(t.TempDir(), remote)
	if err != nil {
		t.Fatal(err)
	}
	defer queue.close()
	mount := &filesystem{store: remote, queue: queue, directFiles: remote,
		cloudBuffers: make(chan struct{}, 1),
		open:         make(map[uint64]*openFile), writers: make(map[string]*openFile)}
	code, handle := mount.Create("/file", fuse.O_WRONLY|fuse.O_EXCL, 0)
	if code != 0 {
		t.Fatalf("create returned %d", code)
	}
	if n := mount.Write("/file", []byte("draft"), 0, handle); n != 5 {
		t.Fatalf("write returned %d", n)
	}
	if code := mount.Release("/file", handle); code != 0 {
		t.Fatalf("release returned %d", code)
	}
	if len(remote.ids) != 2 || remote.ids[0] != remote.ids[1] || remote.replays[0] || !remote.replays[1] ||
		remote.commits != 1 || remote.files["file"].body != "draft" {
		t.Fatalf("retry IDs %v, replay flags %v, commits %d, files %+v", remote.ids, remote.replays, remote.commits, remote.files)
	}

	remote.conflict = true
	code, handle = mount.Create("/conflict", fuse.O_WRONLY|fuse.O_EXCL, 0)
	if code != 0 {
		t.Fatalf("create on conflict returned %d", code)
	}
	if code := mount.Release("/conflict", handle); code != fileStatus(storage.ErrFileChanged) {
		t.Fatalf("release on conflict returned %d", code)
	}
	if len(remote.ids) != 3 {
		t.Fatalf("conflicted upload was retried: %v", remote.ids)
	}
}

func TestMountDirectoryTimestamps(t *testing.T) {
	created := time.Date(2024, 3, 1, 10, 20, 30, 0, time.UTC)
	modified := created.Add(time.Hour)
	mount := &filesystem{}
	entry := service.DriveEntry{Directory: true, File: storage.Object{
		Created: &created, LastModified: modified,
	}}

	var stat fuse.Stat_t
	mount.setAttributes(&stat, entry)
	if stat.Mtim != fuse.NewTimespec(modified) || stat.Birthtim != fuse.NewTimespec(created) {
		t.Fatalf("directory timestamps: modified %+v, created %+v", stat.Mtim, stat.Birthtim)
	}

	stat = fuse.Stat_t{}
	entry.File.Created = nil
	mount.setAttributes(&stat, entry)
	if stat.Birthtim != stat.Mtim {
		t.Fatalf("directory creation fallback: got %+v, want %+v", stat.Birthtim, stat.Mtim)
	}
}
