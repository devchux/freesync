//go:build (darwin && macfuse && cgo) || (linux && fuse3 && cgo) || (windows && winfsp && !cgo)

package drive

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/devchux/freesync/internal/storage"
	"github.com/winfsp/cgofuse/fuse"
	"golang.org/x/sync/errgroup"
)

// Check scope with the path reservation held, so publishing can freeze the
// project by reserving its root before releasing the durable queue hold.
func (f *filesystem) deferredMutation(names ...string) error {
	if f.deferProject == "" {
		return nil
	}
	f.queue.mu.Lock()
	defer f.queue.mu.Unlock()
	if f.queue.deferred.Publishing {
		return fs.ErrPermission
	}
	for _, name := range names {
		key := strings.TrimPrefix(name, "/")
		if f.deferProject == "." {
			if key == "" {
				return fs.ErrPermission
			}
			continue
		}
		if key == "" || key == f.deferProject || !pathWithin(key, f.deferProject) {
			return fs.ErrPermission
		}
	}
	return nil
}

func (f *filesystem) runDeferred(ctx context.Context, location string, run *DeferredRun) error {
	if run.Command != nil {
		if filepath.VolumeName(location) == location {
			location += string(os.PathSeparator)
		}
		dir := filepath.Join(location, filepath.FromSlash(run.Project))
		if err := waitForProject(ctx, location, dir); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "FreeSync deferred session for %q. Changes are held locally until the command succeeds.\n", run.Project)
		if err := run.Command(ctx, dir); err != nil {
			return fmt.Errorf("command failed; deferred changes are held locally: %w", err)
		}
		fmt.Fprintln(os.Stderr, "FreeSync command complete. Local changes are ready.")
	}
	if !f.queue.deferredPublishing() {
		if err := f.releaseDeferred(ctx, run.Project); err != nil {
			return err
		}
	}
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		status := f.syncStatus()
		switch status.state() {
		case "synced":
			if err := f.queue.finishDeferred(); err != nil {
				return err
			}
			fmt.Fprintln(os.Stderr, "FreeSync cloud sync complete.")
			return nil
		case "needs attention":
			f.printMountStatus(status)
			return errors.New("deferred publication needs attention")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (f *filesystem) releaseDeferred(ctx context.Context, project string) error {
	release := f.reservePaths(project)
	defer release()
	if err := ctx.Err(); err != nil {
		return err
	}
	status := f.syncStatus()
	if status.state() == "needs attention" {
		return errors.New("deferred changes remain held locally; resolve write errors before publishing")
	}
	if status.open != 0 {
		return fmt.Errorf("close any files open for writing before publishing: %w", errWritePending)
	}
	return f.queue.publishDeferred()
}

// FUSE can call Init just before the mount becomes visible to external processes.
func waitForProject(ctx context.Context, mountRoot, dir string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		info, err := os.Lstat(dir)
		if err == nil && info.IsDir() {
			for current := filepath.Clean(dir); current != filepath.Clean(mountRoot); {
				parent := filepath.Dir(current)
				if parent == current {
					return fmt.Errorf("working folder %q is outside the mount", dir)
				}
				info, err := os.Lstat(parent)
				if err != nil || !info.IsDir() {
					return fmt.Errorf("working folder ancestor %q must be a directory", parent)
				}
				current = parent
			}
			return nil
		}
		if err == nil || !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("deferred project %q must be a mounted directory", dir)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("deferred project %q was not available: %w", dir, ctx.Err())
		case <-ticker.C:
		}
	}
}

func (f *filesystem) renameDeferredDirectory(ctx context.Context, to, source, dest string) int {
	var removeTarget writeJob
	target, err := f.lookup(ctx, to)
	if err == nil {
		if !target.Directory {
			return -fuse.ENOTDIR
		}
		children, err := f.entries(ctx, dest)
		if err != nil {
			return fileStatus(err)
		}
		if len(children) != 0 {
			return -fuse.ENOTEMPTY
		}
		if staged, pending := f.queue.pending(dest); pending && staged.Directory {
			removeTarget = writeJob{ID: rand.Text(), Key: dest, RemoveDirectory: true, After: staged.ID}
		} else {
			removeTarget, err = f.observeDirectoryRemoval(ctx, dest)
			if err != nil {
				return deferredDirectoryStatus(err)
			}
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fileStatus(err)
	}
	parent, err := f.lookup(ctx, path.Dir(to))
	if err != nil {
		return fileStatus(err)
	}
	if !parent.Directory {
		return -fuse.ENOTDIR
	}
	if removeTarget.ID == "" {
		if _, pending := f.queue.pending(dest); !pending {
			err = f.queue.renameStagedDirectory(source, dest)
			if !errors.Is(err, errors.ErrUnsupported) {
				return deferredDirectoryStatus(err)
			}
		}
	}
	return deferredDirectoryStatus(f.stageDeferredTree(ctx, source, dest, removeTarget))
}

func (f *filesystem) removeDeferredDirectory(ctx context.Context, name, key string) int {
	entry, err := f.lookup(ctx, name)
	if err != nil {
		return fileStatus(err)
	}
	if !entry.Directory {
		return -fuse.ENOTDIR
	}
	entries, err := f.entries(ctx, key)
	if err != nil {
		return fileStatus(err)
	}
	if len(entries) != 0 {
		return -fuse.ENOTEMPTY
	}
	err = f.queue.removeStagedDirectory(key)
	if errors.Is(err, errors.ErrUnsupported) {
		job, observeErr := f.observeDirectoryRemoval(ctx, key)
		if observeErr != nil {
			return deferredDirectoryStatus(observeErr)
		}
		err = f.queue.enqueue(job)
	}
	return deferredDirectoryStatus(err)
}

func deferredDirectoryStatus(err error) int {
	if errors.Is(err, errors.ErrUnsupported) {
		return -fuse.ENOTSUP
	}
	return fileStatus(err)
}

func (f *filesystem) observeDirectoryRemoval(ctx context.Context, key string) (writeJob, error) {
	remote, ok := f.store.(interface {
		DirectoryRevision(context.Context, string) (string, error)
	})
	if !ok {
		return writeJob{}, errors.ErrUnsupported
	}
	revision, err := remote.DirectoryRevision(ctx, key)
	return writeJob{ID: rand.Text(), Key: key, Revision: revision, RemoveDirectory: true}, err
}

// Stage the original tree as revision-checked file moves and directory jobs.
// Publish the journal changes atomically so lookups never see half a rename.
func (f *filesystem) stageDeferredTree(ctx context.Context, source, dest string, removeTarget writeJob) (err error) {
	if f.queue.deferredSubtreeBusy(source, dest) {
		return errWritePending
	}
	var jobs, newBodies []writeJob
	defer func() {
		if err != nil && !errors.Is(err, errJournalUnavailable) {
			for _, job := range newBodies {
				f.queue.removeBody(job)
			}
		}
	}()
	stageCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	group, stageCtx := errgroup.WithContext(stageCtx)
	group.SetLimit(12)
	type stagedMove struct {
		index int
		job   writeJob
	}
	var moves []*stagedMove
	stageFile := func(from, to string, index int) {
		move := &stagedMove{index: index}
		moves = append(moves, move)
		group.Go(func() error {
			job, err := f.prepareDeferredFileMove(stageCtx, from, to, "")
			move.job = job
			return err
		})
	}
	collectErr := f.collectDeferredTree(stageCtx, source, dest, removeTarget.ID, &jobs, stageFile)
	if collectErr != nil {
		cancel()
	}
	stageErr := group.Wait()
	for _, move := range moves {
		if move.job.Body != "" {
			jobs[move.index] = move.job
			newBodies = append(newBodies, move.job)
		}
	}
	if err := errors.Join(stageErr, collectErr); err != nil {
		return err
	}
	if removeTarget.ID != "" {
		jobs = append([]writeJob{removeTarget}, jobs...)
	}
	return f.queue.moveDeferredTree(source, dest, jobs)
}

func (f *filesystem) collectDeferredTree(ctx context.Context, source, dest, replaceAfter string, jobs *[]writeJob, stageFile func(string, string, int)) error {
	directory := writeJob{ID: rand.Text(), Key: dest, Directory: true, Modified: time.Now()}
	if prior, ok := f.queue.pending(dest); ok {
		directory.After = prior.ID
	}
	if replaceAfter != "" {
		directory.After = replaceAfter
	}
	var remove writeJob
	if staged, ok := f.queue.pending(source); ok && staged.Directory && staged.Key == source {
		f.queue.mu.Lock()
		sealed := f.queue.sealedJob(staged) || len(f.queue.deferredJobs.dependents[staged.ID]) != 0
		f.queue.mu.Unlock()
		if !sealed && staged.After == "" && directory.After == "" {
			staged.Key = dest
			directory = staged
		} else {
			remove = writeJob{ID: rand.Text(), Key: source, After: staged.ID, RemoveDirectory: true}
		}
	} else {
		var err error
		remove, err = f.observeDirectoryRemoval(ctx, source)
		if err != nil {
			return err
		}
	}
	*jobs = append(*jobs, directory)
	entries, err := f.entries(ctx, source)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		from, to := path.Join(source, entry.Name), path.Join(dest, entry.Name)
		if entry.Directory {
			if err := f.collectDeferredTree(ctx, from, to, "", jobs, stageFile); err != nil {
				return err
			}
			continue
		}
		if move, ok := f.queue.rewriteUnsentMove(from, to, ""); ok {
			*jobs = append(*jobs, move)
			continue
		}
		stageFile(from, to, len(*jobs))
		*jobs = append(*jobs, writeJob{})
	}
	if remove.ID != "" {
		*jobs = append(*jobs, remove)
	}
	return nil
}

func (f *filesystem) renameDeferredFile(ctx context.Context, from, to string) error {
	parent, err := f.lookupRecent(ctx, path.Dir("/"+to))
	if err != nil {
		return err
	}
	if !parent.Directory {
		return fuse.Error(-fuse.ENOTDIR)
	}
	var revision string
	target, err := f.lookupRecent(ctx, "/"+to)
	switch {
	case err == nil:
		if target.Directory {
			return fuse.Error(-fuse.EISDIR)
		}
		if _, pending := f.queue.pending(to); !pending {
			info, err := f.editableFile(ctx, to)
			if err != nil {
				return err
			}
			revision = info.Revision
		}
	case !errors.Is(err, fs.ErrNotExist):
		return err
	}
	if move, ok := f.queue.rewriteUnsentMove(from, to, revision); ok {
		return f.queue.recordDeferredMoves([]writeJob{move})
	}
	job, err := f.prepareDeferredFileMove(ctx, from, to, revision)
	if err != nil {
		return err
	}
	if err := f.queue.recordDeferredMoves([]writeJob{job}); err != nil {
		if !errors.Is(err, errJournalUnavailable) {
			f.queue.removeBody(job)
		}
		return err
	}
	return nil
}

// The caller pins the source and destination snapshots during staging.
func (f *filesystem) prepareDeferredFileMove(ctx context.Context, from, to, revision string) (writeJob, error) {
	var sourceAfter string
	var info storage.FileInfo
	var copyBody func(*os.File) error
	if previous, staged, err := f.queue.localFile(from); err == nil {
		defer previous.Close()
		info, sourceAfter = staged.fileInfo(), staged.ID
		copyBody = func(body *os.File) error {
			_, err := io.Copy(body, previous)
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return writeJob{}, err
	} else {
		var err error
		info, err = f.editableFile(ctx, from)
		if err != nil {
			return writeJob{}, err
		}
		copyBody = func(body *os.File) error { return f.download(ctx, info, body) }
	}
	body, err := os.CreateTemp(f.queue.dir, "upload-*")
	if err != nil {
		return writeJob{}, err
	}
	err = f.queue.withSpoolSize(body, info.Size, func() error { return copyBody(body) })
	var checksum string
	if err == nil {
		checksum, err = stagedChecksum(body, info.Size)
	}
	if err := f.queue.seal(body, err); err != nil {
		return writeJob{}, err
	}
	id := rand.Text()
	if info.Symlink {
		id = storage.SymlinkPrefix + id
	}
	job := writeJob{ID: id, Key: to, Source: from, SourceRevision: info.Revision,
		SourceAfter: sourceAfter, Revision: revision, Body: filepath.Base(body.Name()),
		Size: info.Size, Modified: info.LastModified, Checksum: checksum, Symlink: info.Symlink}
	if prior, ok := f.queue.pending(to); ok {
		job.After = prior.ID
	}
	return job, nil
}
