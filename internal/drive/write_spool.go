package drive

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/devchux/freesync/internal/database"
	"github.com/devchux/freesync/internal/service"
)

// WriteConfig selects a metadata database and a directory for local file data.
type WriteConfig struct {
	SpoolDir        string
	Database        database.Config
	SpoolLimit      int64
	Deferred        *DeferredRun
	SyncStatus      func(string)
	OperationsReady func(*Operations)
}

const journalTimeout = 10 * time.Second
const moveScratchPrefix = "tree-move-scratch-"

func openWriteQueue(dir string, remote writeRemote, config database.Config) (*writeQueue, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	q := &writeQueue{dir: dir, remote: remote, jobs: make(map[string]writeJob), held: make(map[string]bool),
		running: make(map[string]bool), blockedBy: make(map[string]string)}
	if err := q.openSpool(config); err != nil {
		q.close()
		return nil, err
	}
	return q, nil
}

func (q *writeQueue) openSpool(config database.Config) error {
	var err error
	q.lock, err = os.OpenFile(filepath.Join(q.dir, "mount.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	if err := lockSpool(q.lock); err != nil {
		return fmt.Errorf("lock local write spool: %w", err)
	}
	// Scratch copies can be rebuilt from the observed source revision after a crash.
	entries, err := os.ReadDir(q.dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Type().IsRegular() && strings.HasPrefix(entry.Name(), moveScratchPrefix) {
			if err := os.Remove(filepath.Join(q.dir, entry.Name())); err != nil {
				return fmt.Errorf("remove interrupted move scratch file: %w", err)
			}
		}
	}
	id, err := q.spoolID()
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	q.journal, err = service.OpenWriteJournal(ctx, config, id)
	if err != nil {
		return fmt.Errorf("open write queue database: %w", err)
	}
	records, err := q.journal.List(ctx)
	if err != nil {
		return err
	}
	for _, record := range records {
		job, err := decodeJob(record)
		if err != nil {
			return err
		}
		q.setJob(job)
	}
	if err := q.importLegacy(ctx); err != nil {
		return err
	}
	checkpointID := sha256.Sum256([]byte("checkpoint:" + id))
	q.checkpointJournal, err = service.OpenWriteJournal(ctx, config, hex.EncodeToString(checkpointID[:]))
	if err != nil {
		return fmt.Errorf("open checkpoint journal: %w", err)
	}
	q.checkpoints = make(map[string]checkpoint)
	q.recoveredCheckpoints = make(map[string]bool)
	return q.loadCheckpoints(ctx)
}

func (q *writeQueue) spoolID() (string, error) {
	name := filepath.Join(q.dir, "queue.id")
	data, err := os.ReadFile(name)
	if errors.Is(err, fs.ErrNotExist) {
		id := rand.Text()
		return id, q.writeMarker(name, id)
	}
	if err != nil {
		return "", err
	}
	if len(data) == 0 || len(data) > 64 {
		return "", errors.New("invalid local write queue ID")
	}
	return string(data), nil
}

func (q *writeQueue) writeMarker(name, value string) error {
	file, err := os.CreateTemp(q.dir, "marker-*")
	if err != nil {
		return err
	}
	_, err = file.WriteString(value)
	if err := q.seal(file, err); err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if err := os.Rename(file.Name(), name); err != nil {
		return err
	}
	return q.syncDirectory()
}

func decodeJob(record service.WriteRecord) (writeJob, error) {
	var job writeJob
	if err := json.Unmarshal([]byte(record.Payload), &job); err != nil {
		return job, err
	}
	if job.ID == "" || job.ID != record.ID || job.After == job.ID || job.SourceAfter == job.ID ||
		(job.After != "" || job.SourceAfter != "") && job.Order == 0 {
		return job, errors.New("write queue contains an invalid job ID")
	}
	if job.Body != "" && (filepath.Base(job.Body) != job.Body || !strings.HasPrefix(job.Body, "upload-")) {
		return job, errors.New("write queue contains an invalid staged file name")
	}
	if job.RemoveDirectory && (job.Directory || !ValidDeferredProject(job.Key) || job.Body != "" ||
		job.Source != "" || job.Revision == "*" || job.Delta != nil || job.CopyMove || job.Size != 0) {
		return job, errors.New("write queue contains an invalid deferred directory removal")
	}
	if job.Directory && (!fs.ValidPath(job.Key) || job.Key == "." || job.Body != "" ||
		job.Source != "" || job.Revision != "" || job.Delta != nil || job.Size != 0) {
		return job, errors.New("write queue contains an invalid directory operation")
	}
	if job.Copied && !job.CopyMove || job.CopyMove && (job.Directory || job.Body != "" || job.Delta != nil ||
		job.Source == job.Key || !fs.ValidPath(job.Source) || job.Source == "." || (len(job.Tree) == 0 && job.SourceRevision == "") ||
		job.SourceRevision == "*" || job.Revision == "*" || !fs.ValidPath(job.Key) || job.Key == ".") {
		return job, errors.New("write queue contains an invalid server-side move")
	}
	if len(job.Tree) > 0 && pathsNested(job.Source, job.Key) {
		return job, errors.New("invalid directory move paths")
	}
	if job.TreeProgress < 0 || job.TreeProgress > 2*len(job.Tree) || len(job.Tree) > 0 && !job.CopyMove {
		return job, errors.New("invalid directory move progress")
	}
	for _, item := range job.Tree {
		suffix, ok := strings.CutPrefix(item.Source, job.Source+"/")
		if !ok || item.Destination != job.Key+"/"+suffix || item.Revision == "" || item.Revision == "*" ||
			item.DestinationRevision == "*" || (item.DestinationRevision != "" && suffix != "") {
			return job, errors.New("invalid directory move object")
		}
	}
	if !validDelta(job) {
		return job, errors.New("write queue contains an invalid staged patch")
	}
	return job, nil
}

func (q *writeQueue) importLegacy(ctx context.Context) error {
	marker := filepath.Join(q.dir, "legacy.imported")
	if _, err := os.Stat(marker); err == nil {
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	legacy := filepath.Join(q.dir, "queue.sqlite")
	if _, err := os.Stat(legacy); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	records, err := service.LegacyWriteRecords(ctx, legacy)
	if err != nil {
		return err
	}
	for _, record := range records {
		if _, exists := q.jobs[record.ID]; exists {
			continue
		}
		job, err := decodeJob(record)
		if err != nil {
			return err
		}
		if err := q.journal.Save(ctx, record); err != nil {
			return err
		}
		q.setJob(job)
	}
	return q.writeMarker(marker, "1")
}

func (q *writeQueue) record(job writeJob) error {
	if job.Order == 0 && q.deferred != nil {
		if _, existing := q.jobs[job.ID]; !existing {
			q.orderSuccessor(&job)
		}
	}
	raw, err := json.Marshal(job)
	if err != nil {
		return err
	}
	if err := q.updateJournal(func(ctx context.Context) error {
		return q.journal.Save(ctx, service.WriteRecord{ID: job.ID, Payload: string(raw)})
	}); err != nil {
		return err
	}
	q.setJob(job)
	if !job.Attempted {
		q.report(job, "pending")
	}
	return nil
}

// A failed remote database request can have committed. Freeze the in-memory
// queue and retain staged bytes until a remount reads the authoritative state.
func (q *writeQueue) updateJournal(update func(context.Context) error) error {
	if q.journalErr != nil {
		return q.journalErr
	}
	ctx, cancel := context.WithTimeout(context.Background(), journalTimeout)
	defer cancel()
	if err := update(ctx); err != nil {
		q.journalErr = errors.Join(errJournalUnavailable, err)
	}
	return q.journalErr
}

func (q *writeQueue) close() {
	if q.checkpointJournal != nil {
		q.checkpointJournal.Close()
	}
	if q.journal != nil {
		q.journal.Close()
	}
	if q.lock != nil {
		q.lock.Close()
	}
}

func (q *writeQueue) snapshot(key, revision string, file *os.File) (writeJob, error) {
	info, err := file.Stat()
	if err != nil {
		return writeJob{}, err
	}
	return q.stage(key, revision, info, nil, func(body *os.File) error {
		_, err := io.Copy(body, io.NewSectionReader(file, 0, info.Size()))
		return err
	})
}

func (q *writeQueue) stage(key, revision string, info fs.FileInfo, delta *writeDelta, write func(*os.File) error) (writeJob, error) {
	body, err := os.CreateTemp(q.dir, "upload-*")
	if err != nil {
		return writeJob{}, err
	}
	err = q.withSpoolSize(body, info.Size(), func() error { return write(body) })
	var checksum string
	if err == nil {
		checksum, err = stagedChecksum(body, info.Size())
	}
	if err := q.seal(body, err); err != nil {
		return writeJob{}, err
	}
	return writeJob{ID: rand.Text(), Key: key, Revision: revision, Body: filepath.Base(body.Name()),
		Size: info.Size(), Modified: info.ModTime(), Delta: delta, Checksum: checksum}, nil
}

func stagedChecksum(body *os.File, size int64) (string, error) {
	hash := sha256.New()
	n, err := io.Copy(hash, io.NewSectionReader(body, 0, size))
	if err != nil {
		return "", err
	}
	if n != size {
		return "", io.ErrUnexpectedEOF
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// seal makes a staged file durable before its name goes into the journal.
func (q *writeQueue) seal(body *os.File, err error) error {
	if err == nil {
		err = body.Sync()
	}
	err = errors.Join(err, body.Close())
	if err == nil {
		err = q.syncDirectory()
	}
	if err != nil {
		q.removeSpoolFile(body.Name())
	}
	return err
}

func (q *writeQueue) syncDirectory() error {
	if runtime.GOOS == "windows" {
		return nil
	}
	dir, err := os.Open(q.dir)
	if err != nil {
		return err
	}
	return errors.Join(dir.Sync(), dir.Close())
}

// movePending handles an editor's temporary file before its first upload.

func (q *writeQueue) save(key, revision, previous string, file *os.File) (string, error) {
	return q.saveSnapshot(key, previous, func() (writeJob, error) {
		return q.snapshot(key, revision, file)
	})
}

func (q *writeQueue) saveSnapshot(key, previous string, snapshot func() (writeJob, error)) (string, error) {
	q.mu.Lock()
	_, _, err := q.editSnapshot(key, previous)
	q.mu.Unlock()
	if err != nil {
		return "", err
	}

	// The edit holds its path in the queue. Materializing a snapshot may
	// download unchanged ranges, so leave other paths free during that I/O.
	newJob, err := snapshot()
	if err != nil {
		return "", err
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	job, exists, err := q.editSnapshot(key, previous)
	if err != nil {
		return "", fmt.Errorf("local upload retained at %s: %w", filepath.Join(q.dir, newJob.Body), err)
	}
	replace := exists && job.Key == key && !q.sealedJob(job)
	if replace {
		newJob.ID, newJob.Order = job.ID, job.Order
		newJob.After, newJob.SourceAfter = job.After, job.SourceAfter
		newJob.Source, newJob.SourceRevision = job.Source, job.SourceRevision
	} else if exists {
		newJob.After = job.ID
		q.orderSuccessor(&newJob)
	}
	if err := q.record(newJob); err != nil {
		return "", fmt.Errorf("local upload retained at %s: %w", filepath.Join(q.dir, newJob.Body), err)
	}
	if replace {
		q.removeBody(job)
	}
	return newJob.ID, nil
}

// editSnapshot validates the writer reservation and the snapshot it observed.
// The caller holds q.mu.
func (q *writeQueue) editSnapshot(key, previous string) (writeJob, bool, error) {
	if q.journalErr != nil {
		return writeJob{}, false, q.journalErr
	}
	job, exists := q.active(key)
	if !q.held[key] || (exists && (job.ID != previous || job.Attempted && q.deferred == nil || (job.Source != "" && q.deferred == nil))) ||
		(!exists && previous != "") {
		return writeJob{}, false, errWritePending
	}
	return job, exists, nil
}
