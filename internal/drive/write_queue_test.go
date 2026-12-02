package drive

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/devchux/freesync/internal/database"
	"github.com/devchux/freesync/internal/storage"
)

func openTestQueue(dir string, remote writeRemote) (*writeQueue, error) {
	config := database.Config{Type: database.SQLite, Address: filepath.Join(dir, "test.sqlite")}
	return openWriteQueue(dir, remote, config)
}

type testObject struct {
	body     string
	revision string
	commitID string
}

type testRemote struct {
	files       map[string]testObject
	writeError  error
	deleteError error
	commits     int
}

func (r *testRemote) CommitWrite(_ context.Context, key, revision, commitID string, replay bool, body io.ReadSeeker) error {
	if r.writeError != nil {
		return r.writeError
	}
	current := r.files[key]
	if replay && current.commitID == commitID {
		return nil
	}
	if current.revision != revision {
		return storage.ErrFileChanged
	}
	data, err := io.ReadAll(body)
	if err != nil {
		return err
	}
	r.commits++
	r.files[key] = testObject{body: string(data), revision: commitID, commitID: commitID}
	return nil
}

func (r *testRemote) CommitDelete(_ context.Context, key, revision string) error {
	if r.deleteError != nil {
		return r.deleteError
	}
	if file, exists := r.files[key]; exists && file.revision != revision {
		return storage.ErrFileChanged
	}
	delete(r.files, key)
	return nil
}

func stageTestWrite(t *testing.T, q *writeQueue, key, revision, text string) writeJob {
	t.Helper()
	file, err := os.CreateTemp(t.TempDir(), "source-*")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.WriteString(text); err != nil {
		t.Fatal(err)
	}
	job, err := q.snapshot(key, revision, file)
	if err != nil {
		t.Fatal(err)
	}
	return job
}

func TestWriteQueueRecoversAfterRestart(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	offline := errors.New("offline")
	remote := &testRemote{files: make(map[string]testObject), writeError: offline}
	queue, err := openTestQueue(dir, remote)
	if err != nil {
		t.Fatal(err)
	}
	if another, err := openTestQueue(dir, remote); err == nil {
		another.close()
		queue.close()
		t.Fatal("a second queue acquired the same journal")
	}
	job := stageTestWrite(t, queue, "report.txt", "", "saved while offline")
	if err := queue.enqueue(job); err != nil {
		queue.close()
		t.Fatal(err)
	}
	queued, _ := queue.pending(job.Key)
	if err := queue.process(ctx, queued.ID); !errors.Is(err, offline) {
		queue.close()
		t.Fatalf("offline upload = %v", err)
	}
	queue.close()

	remote.writeError = nil
	queue, err = openTestQueue(dir, remote)
	if err != nil {
		t.Fatal(err)
	}
	defer queue.close()
	if err := queue.process(ctx, queued.ID); err != nil {
		t.Fatal(err)
	}
	if remote.files[job.Key].body != "saved while offline" {
		t.Fatalf("replayed remote file = %+v", remote.files[job.Key])
	}
	if _, pending := queue.pending(job.Key); pending {
		t.Fatal("completed upload is still queued")
	}
	if _, err := os.Stat(filepath.Join(dir, job.Body)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("completed upload left a staged copy: %v", err)
	}
}

func TestWriteQueueRenameRecoversBetweenCopyAndDelete(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	offline := errors.New("delete interrupted")
	remote := &testRemote{files: map[string]testObject{"old": {body: "contents", revision: "original"}}, deleteError: offline}
	queue, err := openTestQueue(dir, remote)
	if err != nil {
		t.Fatal(err)
	}
	job := stageTestWrite(t, queue, "new", "", "contents")
	job.Source, job.SourceRevision = "old", "original"
	if err := queue.enqueue(job); err != nil {
		queue.close()
		t.Fatal(err)
	}
	queued, _ := queue.pending("new")
	if err := queue.process(ctx, queued.ID); !errors.Is(err, offline) {
		queue.close()
		t.Fatalf("interrupted rename = %v", err)
	}
	if remote.files["old"].body != "contents" || remote.files["new"].body != "contents" {
		queue.close()
		t.Fatal("rename did not retain the source until deletion")
	}
	queue.close()

	remote.deleteError = nil
	queue, err = openTestQueue(dir, remote)
	if err != nil {
		t.Fatal(err)
	}
	defer queue.close()
	if err := queue.process(ctx, queued.ID); err != nil {
		t.Fatal(err)
	}
	if _, exists := remote.files["old"]; exists || remote.commits != 1 {
		t.Fatalf("rename replay state = %+v with %d upload commits", remote.files, remote.commits)
	}
}

func TestWriteQueueKeepsConflictingEditLocal(t *testing.T) {
	ctx := context.Background()
	remote := &testRemote{files: map[string]testObject{"file": {body: "newer remote", revision: "new"}}}
	queue, err := openTestQueue(t.TempDir(), remote)
	if err != nil {
		t.Fatal(err)
	}
	defer queue.close()
	job := stageTestWrite(t, queue, "file", "old", "local edit")
	if err := queue.enqueue(job); err != nil {
		t.Fatal(err)
	}
	queued, _ := queue.pending(job.Key)
	if err := queue.process(ctx, queued.ID); !errors.Is(err, storage.ErrFileChanged) {
		t.Fatalf("stale upload = %v", err)
	}
	if !queue.jobs[queued.ID].Blocked || remote.files["file"].body != "newer remote" {
		t.Fatal("conflict did not preserve the remote file and queue record")
	}
	local, err := os.ReadFile(filepath.Join(queue.dir, job.Body))
	if err != nil || string(local) != "local edit" {
		t.Fatalf("retained local data = %q, %v", local, err)
	}
}

func TestFreshManagedSpool(t *testing.T) {
	dir := t.TempDir()
	config := database.Config{Type: database.SQLite, Address: filepath.Join(dir, "queue.sqlite")}
	queue, err := openWriteQueue(dir, &testRemote{}, config)
	if err != nil {
		t.Fatal(err)
	}
	defer queue.close()
}

func TestImportPreviousLocalJournal(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	previous, err := database.Open(ctx, database.Config{Type: database.SQLite, Address: filepath.Join(dir, "queue.sqlite")})
	if err != nil {
		t.Fatal(err)
	}
	defer previous.Close()
	if _, err := previous.Exec("CREATE TABLE writes (id TEXT PRIMARY KEY, job BLOB NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	if _, err := previous.Exec("INSERT INTO writes VALUES (?, ?)", "legacy-job",
		`{"ID":"legacy-job","Key":"report","Body":"upload-legacy","Size":5}`); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "upload-legacy"), []byte("saved"), 0o600); err != nil {
		t.Fatal(err)
	}

	remote := &testRemote{files: make(map[string]testObject)}
	queue, err := openTestQueue(dir, remote)
	if err != nil {
		t.Fatal(err)
	}
	if err := queue.process(ctx, "legacy-job"); err != nil {
		queue.close()
		t.Fatal(err)
	}
	queue.close()
	if remote.files["report"].body != "saved" {
		t.Fatalf("imported file = %+v", remote.files["report"])
	}
	queue, err = openTestQueue(dir, remote)
	if err != nil {
		t.Fatal(err)
	}
	defer queue.close()
	if _, pending := queue.pending("report"); pending {
		t.Fatal("reopening imported a completed legacy job again")
	}
}

func TestJournalFailureKeepsStagedBytes(t *testing.T) {
	dir := t.TempDir()
	queue, err := openTestQueue(dir, &testRemote{})
	if err != nil {
		t.Fatal(err)
	}
	defer queue.close()
	if _, _, err := queue.beginEdit("file"); err != nil {
		t.Fatal(err)
	}
	defer queue.endEdit("file")
	if err := queue.journal.Close(); err != nil {
		t.Fatal(err)
	}
	draft, err := os.CreateTemp(dir, "edit-*")
	if err != nil {
		t.Fatal(err)
	}
	defer draft.Close()
	if _, err := draft.WriteString("local changes"); err != nil {
		t.Fatal(err)
	}
	if _, err := queue.save("file", "", "", draft); !errors.Is(err, errJournalUnavailable) {
		t.Fatalf("queue save error = %v", err)
	}
	bodies, err := filepath.Glob(filepath.Join(dir, "upload-*"))
	if err != nil || len(bodies) != 1 {
		t.Fatalf("staged files = %v, error %v", bodies, err)
	}
	content, err := os.ReadFile(bodies[0])
	if err != nil || string(content) != "local changes" {
		t.Fatalf("staged body = %q, error %v", content, err)
	}
	if _, _, err := queue.beginEdit("other"); !errors.Is(err, errJournalUnavailable) {
		t.Fatalf("further writes after a journal error = %v", err)
	}
}

type folderQueueRemote struct {
	testRemote
	folderError error
	published   []string
}

func (r *folderQueueRemote) MakeDirectory(_ context.Context, key string) error {
	if r.folderError != nil {
		return r.folderError
	}
	r.published = append(r.published, key)
	return nil
}

func (r *folderQueueRemote) CommitWrite(ctx context.Context, key, revision, id string, replay bool, body io.ReadSeeker) error {
	r.published = append(r.published, key)
	return r.testRemote.CommitWrite(ctx, key, revision, id, replay, body)
}

func TestWriteQueueRestoresFolderDependencies(t *testing.T) {
	for _, tc := range []struct {
		name  string
		err   error
		order []string
	}{
		{"publish", nil, []string{"parent", "parent/child", "parent/child/file"}},
		{"conflict", os.ErrExist, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			remote := &folderQueueRemote{testRemote: testRemote{files: make(map[string]testObject)}, folderError: tc.err}
			dir := t.TempDir()
			queue, err := openTestQueue(dir, remote)
			if err != nil {
				t.Fatal(err)
			}
			file := stageTestWrite(t, queue, "parent/child/file", "", "staged")
			for _, job := range []writeJob{file, {Key: "parent/child", Directory: true}, {Key: "parent", Directory: true}} {
				if err := queue.enqueue(job); err != nil {
					queue.close()
					t.Fatal(err)
				}
			}
			queue.close()
			queue, err = openTestQueue(dir, remote)
			if err != nil {
				t.Fatal(err)
			}
			defer queue.close()
			if parent, ok := queue.pending("parent"); !ok || !parent.Directory {
				t.Fatal("pending directory did not survive remount")
			}
			queue.drain(context.Background())
			if !slices.Equal(remote.published, tc.order) {
				t.Fatalf("publication order = %v, want %v", remote.published, tc.order)
			}
			if tc.err != nil {
				job, ok := queue.pending(file.Key)
				if !ok || job.Attempted || queue.blockedBy[job.ID] != "parent" {
					t.Fatalf("descendant did not remain staged behind the conflicting folder: %+v", job)
				}
				if _, err := os.Stat(filepath.Join(dir, job.Body)); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

type concurrentQueueRemote struct {
	largeStarted chan struct{}
	smallDone    chan struct{}
}

func (r *concurrentQueueRemote) CommitWrite(ctx context.Context, key, _, _ string, _ bool, _ io.ReadSeeker) error {
	if key == "large" {
		close(r.largeStarted)
		<-ctx.Done()
		return ctx.Err()
	}
	close(r.smallDone)
	return nil
}

func (*concurrentQueueRemote) CommitDelete(context.Context, string, string) error {
	return errors.New("unexpected delete")
}

func TestWriteQueuePublishesWhileLargeUploadIsInFlight(t *testing.T) {
	remote := &concurrentQueueRemote{largeStarted: make(chan struct{}), smallDone: make(chan struct{})}
	queue, err := openTestQueue(t.TempDir(), remote)
	if err != nil {
		t.Fatal(err)
	}
	defer queue.close()
	if err := queue.enqueue(stageTestWrite(t, queue, "large", "", "large body")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	done := make(chan struct{})
	go func() {
		defer close(done)
		queue.run(ctx)
	}()
	defer func() { cancel(); <-done }()
	select {
	case <-remote.largeStarted:
	case <-ctx.Done():
		t.Fatal("large upload did not start")
	}
	if err := queue.enqueue(stageTestWrite(t, queue, "small", "", "small body")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-remote.smallDone:
	case <-ctx.Done():
		t.Fatal("small upload waited for the large upload")
	}
}

type testCopyMover struct {
	testRemote
	copyCalls   int
	finishCalls int
	finishErr   error
}

func (*testCopyMover) CanCopyMove(int64) bool { return true }

func (r *testCopyMover) CopyMove(_ context.Context, source, sourceRevision, destination, revision, id string, _ bool) error {
	r.copyCalls++
	current, exists := r.files[source]
	if !exists || current.revision != sourceRevision || r.files[destination].revision != revision {
		return storage.ErrFileChanged
	}
	r.files[destination] = testObject{body: current.body, revision: id, commitID: id}
	return nil
}

func (r *testCopyMover) FinishCopyMove(ctx context.Context, source, sourceRevision, destination, id string) error {
	r.finishCalls++
	if r.finishErr != nil {
		return r.finishErr
	}
	if r.files[destination].commitID != id {
		return storage.ErrFileChanged
	}
	return r.CommitDelete(ctx, source, sourceRevision)
}

func TestWriteQueueResumesServerSideMoveAfterCopy(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	offline := errors.New("offline before delete")
	remote := &testCopyMover{
		testRemote: testRemote{files: map[string]testObject{"source": {body: "contents", revision: "base"}}},
		finishErr:  offline,
	}
	queue, err := openTestQueue(dir, remote)
	if err != nil {
		t.Fatal(err)
	}
	err = queue.moveByCopy(ctx, writeJob{Key: "destination", Source: "source", SourceRevision: "base"})
	job, ok := queue.pending("source")
	queue.close()
	if !errors.Is(err, offline) || !ok || !job.Copied {
		t.Fatalf("move did not retain the completed copy phase: %+v, %v", job, err)
	}
	remote.finishErr = nil
	queue, err = openTestQueue(dir, remote)
	if err != nil {
		t.Fatal(err)
	}
	defer queue.close()
	if err := queue.process(ctx, job.ID); err != nil {
		t.Fatal(err)
	}
	if _, exists := remote.files["source"]; exists || remote.files["destination"].body != "contents" ||
		remote.copyCalls != 1 || remote.finishCalls != 2 || remote.commits != 0 {
		t.Fatalf("move replay copied again or lost data: %v", remote.files)
	}
}

func (r *testCopyMover) CheckDirectoryMoveSource(_ context.Context, source string) error {
	for key := range r.files {
		if strings.HasPrefix(key, source+"/") {
			return storage.ErrFileChanged
		}
	}
	return nil
}

func TestWriteQueueResumesDirectoryMoveAfterCopyingTree(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	offline := errors.New("offline before delete")
	remote := &testCopyMover{
		testRemote: testRemote{files: map[string]testObject{
			"source/":                {revision: "marker"},
			"source/nested/file.txt": {body: "contents", revision: "base"},
		}},
		finishErr: offline,
	}
	queue, err := openTestQueue(dir, remote)
	if err != nil {
		t.Fatal(err)
	}
	tree := []storage.MoveObject{
		{Source: "source/", Destination: "destination/", Revision: "marker"},
		{Source: "source/nested/file.txt", Destination: "destination/nested/file.txt", Revision: "base"},
	}
	err = queue.moveByCopy(ctx, writeJob{Key: "destination", Source: "source", Tree: tree})
	job, ok := queue.pending("source/nested/file.txt")
	queue.close()
	if !errors.Is(err, offline) || !ok || job.TreeProgress != len(tree) || len(remote.files) != 4 {
		t.Fatalf("directory move did not retain both trees after interrupted deletion: %+v, %v", job, err)
	}
	remote.finishErr = nil
	queue, err = openTestQueue(dir, remote)
	if err != nil {
		t.Fatal(err)
	}
	defer queue.close()
	if _, _, err := queue.beginEdit("destination/new.txt"); !errors.Is(err, errWritePending) {
		t.Fatalf("directory move did not reserve its destination subtree: %v", err)
	}
	if err := queue.process(ctx, job.ID); err != nil {
		t.Fatal(err)
	}
	if len(remote.files) != 2 || remote.files["destination/nested/file.txt"].body != "contents" ||
		remote.copyCalls != 2 || remote.finishCalls != 3 {
		t.Fatalf("directory replay copied again or lost data: %v", remote.files)
	}
}

func TestWriteQueueRetainsCorruptedSnapshotOnReplay(t *testing.T) {
	dir := t.TempDir()
	remote := &testRemote{files: make(map[string]testObject)}
	queue, err := openTestQueue(dir, remote)
	if err != nil {
		t.Fatal(err)
	}
	job := stageTestWrite(t, queue, "file", "", "original")
	if err := queue.enqueue(job); err != nil {
		queue.close()
		t.Fatal(err)
	}
	queued, _ := queue.pending(job.Key)
	queue.close()

	body := filepath.Join(dir, job.Body)
	if err := os.WriteFile(body, []byte("modified"), 0o600); err != nil {
		t.Fatal(err)
	}
	queue, err = openTestQueue(dir, remote)
	if err != nil {
		t.Fatal(err)
	}
	defer queue.close()
	if err := queue.process(t.Context(), queued.ID); !errors.Is(err, storage.ErrIntegrity) {
		t.Fatalf("replay returned %v, want a checksum error", err)
	}
	if remote.commits != 0 || !queue.jobs[queued.ID].Blocked {
		t.Fatal("corrupted data reached the provider or the queue failed to block the job")
	}
	if _, err := os.Stat(body); err != nil {
		t.Fatalf("staged snapshot was discarded: %v", err)
	}
}

type testStagedMover struct{ *testCopyMover }

func (*testStagedMover) CopyMove(context.Context, string, string, string, string, string, bool) error {
	return storage.ErrNativeMoveUnsupported
}

func (r *testStagedMover) StageCopyMove(ctx context.Context, item storage.MoveObject, id string, replay bool, body io.ReadWriteSeeker) error {
	source := r.files[item.Source]
	if source.revision != item.Revision {
		return storage.ErrFileChanged
	}
	if _, err := io.WriteString(body, source.body); err != nil {
		return err
	}
	if _, err := body.Seek(0, io.SeekStart); err != nil {
		return err
	}
	return r.CommitWrite(ctx, item.Destination, item.DestinationRevision, id, replay, body)
}

func TestWriteQueueStagesDirectoryMoveWithoutServerCopy(t *testing.T) {
	offline := errors.New("offline before delete")
	remote := &testStagedMover{&testCopyMover{
		testRemote: testRemote{files: map[string]testObject{
			"source/nested/file.txt": {body: "contents", revision: "base"},
		}},
		finishErr: offline,
	}}
	dir := t.TempDir()
	queue, err := openTestQueue(dir, remote)
	if err != nil {
		t.Fatal(err)
	}
	item := storage.MoveObject{Source: "source/nested/file.txt", Destination: "destination/nested/file.txt", Revision: "base"}
	err = queue.moveByCopy(t.Context(), writeJob{Key: "destination", Source: "source", Tree: []storage.MoveObject{item}})
	job, ok := queue.pending(item.Source)
	queue.close()
	if !errors.Is(err, offline) || !ok || job.TreeProgress != 1 || len(remote.files) != 2 {
		t.Fatalf("staged move did not preserve both files before deleting: %+v, %v", job, err)
	}
	queue, err = openTestQueue(dir, remote)
	if err != nil {
		t.Fatal(err)
	}
	defer queue.close()
	remote.finishErr = nil
	if err := queue.process(t.Context(), job.ID); err != nil {
		t.Fatal(err)
	}
	if len(remote.files) != 1 || remote.files[item.Destination].body != "contents" || remote.commits != 1 {
		t.Fatalf("staged move retried its completed upload or lost data: %+v", remote.files)
	}
}
