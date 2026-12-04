package drive

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"math/rand"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/devchux/freesync/internal/chunks"
	"github.com/devchux/freesync/internal/database"
	"github.com/devchux/freesync/internal/managed"
	"github.com/devchux/freesync/internal/route"
	"github.com/devchux/freesync/internal/storage"
)

type managedTestContents map[string][]byte

func (m managedTestContents) New(_ context.Context, key string, data io.ReadSeeker) error {
	if _, exists := m[key]; exists {
		return fs.ErrExist
	}
	body, err := io.ReadAll(data)
	if err == nil {
		m[key] = body
	}
	return err
}
func (m managedTestContents) Delete(_ context.Context, key string) error {
	delete(m, key)
	return nil
}
func (m managedTestContents) Stat(_ context.Context, key string) (storage.FileInfo, error) {
	body, exists := m[key]
	if !exists {
		return storage.FileInfo{}, fs.ErrNotExist
	}
	return storage.FileInfo{Object: storage.Object{Key: key, Size: int64(len(body))}}, nil
}
func (m managedTestContents) ReadRange(_ context.Context, file storage.FileInfo, offset int64, dst []byte) (int, error) {
	return copy(dst, m[file.Key][offset:]), nil
}

func TestManagedDriveConflictAndRestore(t *testing.T) {
	ctx := t.Context()
	var adminToken string
	testConfig := func(env, filename string) database.Config {
		t.Helper()
		address := os.Getenv(env)
		if address == "" {
			return database.Config{Type: database.SQLite, Address: filepath.Join(t.TempDir(), filename)}
		}
		kind, err := database.ParseType(os.Getenv("FREESYNC_TEST_DB_TYPE"))
		if err != nil {
			t.Fatal(err)
		}
		return database.Config{Type: kind, Address: address}
	}
	serve := func(config database.Config, contents managedTestContents) string {
		t.Helper()
		db, err := database.Open(ctx, config)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		server := httptest.NewServer(route.Managed(&managed.Server{DB: db, DatabaseType: config.Type, Contents: contents}))
		if adminToken == "" {
			adminToken, err = managed.RotateBackupToken(ctx, db, config.Type)
			if err != nil {
				t.Fatal(err)
			}
		}
		t.Cleanup(server.Close)
		return server.URL
	}
	client := func(endpoint, token string) *managed.Client {
		t.Helper()
		c, err := managed.NewClient(endpoint, "team", token)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	request := func(c *managed.Client, method, action string, values url.Values) io.ReadCloser {
		t.Helper()
		response, err := c.Request(ctx, method, action, values, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { response.Close() })
		return response
	}
	assertCurrent := func(c *managed.Client, want string) storage.FileInfo {
		t.Helper()
		entries, err := c.ReadDir(ctx, "")
		found := false
		for _, entry := range entries {
			found = found || (entry.Name == "report.txt" && !entry.Directory)
		}
		if err != nil || !found {
			t.Fatalf("listing = %+v, %v", entries, err)
		}
		file, err := c.Stat(ctx, "report.txt")
		if err != nil {
			t.Fatal(err)
		}
		body := make([]byte, file.Size)
		if _, err := c.ReadRange(ctx, file, 0, body); err != nil || string(body) != want {
			t.Fatalf("read = %q, %v, want %q", body, err, want)
		}
		return file
	}

	contents := make(managedTestContents)
	source := testConfig("FREESYNC_TEST_SOURCE_DB", "metadata.sqlite")
	endpoint := serve(source, contents)
	admin := client(endpoint, adminToken)
	const password = "test account password"
	login := func(endpoint, email string) (managed.Account, *managed.Client) {
		t.Helper()
		account, token, err := managed.Login(ctx, endpoint, email, password)
		if err != nil {
			t.Fatal(err)
		}
		return account, client(endpoint, token)
	}
	const aliceEmail, bobEmail, readerEmail = "alice@example.test", "bob@example.test", "reader@example.test"
	for name, email := range map[string]string{"Alice Owner": aliceEmail, "Bob Writer": bobEmail, "Read Only": readerEmail} {
		if err := managed.SignUp(ctx, endpoint, name, email, password); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := managed.Login(ctx, endpoint, aliceEmail, "incorrect password"); err == nil {
		t.Fatal("incorrect password accepted")
	}
	aliceAccount, alice := login(endpoint, aliceEmail)
	_, bob := login(endpoint, bobEmail)
	_, reader := login(endpoint, readerEmail)
	request(alice, http.MethodPost, "create", nil)
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	browser := &http.Client{Jar: jar}
	browserRequest := func(method, path, origin, body string, want int) *http.Response {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, endpoint+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		response, err := browser.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { response.Body.Close() })
		if response.StatusCode != want {
			t.Fatalf("%s %s: got HTTP %d, want %d", method, path, response.StatusCode, want)
		}
		return response
	}
	signin := browserRequest(http.MethodPost, "/auth/login", endpoint, `{"email":"alice@example.test","password":"test account password"}`, http.StatusOK)
	cookies := signin.Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("browser session cookie flags: %+v", cookies)
	}
	browserRequest(http.MethodGet, "/auth/me", "", "", http.StatusOK)
	list := browserRequest(http.MethodGet, "/drives", "", "", http.StatusOK)
	var drives []struct {
		ID    string
		Owner bool
	}
	if err := json.NewDecoder(list.Body).Decode(&drives); err != nil || len(drives) != 1 || drives[0].ID != "team" || !drives[0].Owner {
		t.Fatalf("browser ownership listing: %+v, %v", drives, err)
	}
	browserRequest(http.MethodPost, "/drives/forged/create", "https://other.example.test", "", http.StatusForbidden)
	browserRequest(http.MethodPost, "/auth/logout", endpoint, "", http.StatusNoContent)
	browserRequest(http.MethodGet, "/auth/me", "", "", http.StatusUnauthorized)
	if _, err := admin.Request(ctx, http.MethodGet, "access", nil, nil); !errors.Is(err, managed.ErrSessionExpired) {
		t.Fatalf("admin credential grants drive access: %v", err)
	}
	invite := func(email, writable string, member *managed.Client) {
		t.Helper()
		request(alice, http.MethodPost, "invite", url.Values{"email": {email}, "write": {writable}})
		if err := member.CheckAccess(ctx); !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("pending invitation grants access: %v", err)
		}
		request(member, http.MethodPost, "accept", nil)
	}
	invite(bobEmail, "true", bob)
	request(alice, http.MethodPost, "invite", url.Values{"email": {readerEmail}})
	if err := reader.CheckAccess(ctx); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("pending invitation grants access: %v", err)
	}
	request(alice, http.MethodPost, "grant", url.Values{"email": {readerEmail}})
	if _, err := bob.Request(ctx, http.MethodPost, "invite", url.Values{"email": {readerEmail}}, nil); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("non-owner can invite: %v", err)
	}
	if _, err := reader.Request(ctx, http.MethodPost, "revoke", url.Values{"email": {bobEmail}}, nil); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("non-owner can revoke: %v", err)
	}

	if err := reader.CheckAccess(ctx); err != nil || reader.WritableMount() {
		t.Fatalf("reader permissions: %v", err)
	}
	if err := reader.CommitWrite(ctx, "report.txt", "", "reader", false, strings.NewReader("denied")); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("reader save: %v", err)
	}
	t.Run("Symlink", func(t *testing.T) {
		const key, target = "dependency", "../packages/debug"
		if err := reader.CreateSymlink(ctx, key, "reader-link", target); !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("reader create symlink: %v", err)
		}
		if err := alice.CreateSymlink(ctx, key, "create-link", target); err != nil {
			t.Fatal(err)
		}
		if err := alice.CreateSymlink(ctx, key, "duplicate-link", "another"); !errors.Is(err, fs.ErrExist) {
			t.Fatalf("duplicate create: %v", err)
		}
		file, err := bob.Stat(ctx, key)
		if err != nil || !file.Symlink || file.Size != int64(len(target)) {
			t.Fatalf("stat symlink: %+v, %v", file, err)
		}
		body := make([]byte, file.Size)
		if _, err := bob.ReadRange(ctx, file, 0, body); err != nil || string(body) != target {
			t.Fatalf("read symlink: %q, %v", body, err)
		}
		entries, err := bob.ReadDir(ctx, "")
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, entry := range entries {
			found = found || entry.Name == key && entry.File.Symlink
		}
		if !found {
			t.Fatalf("symlink missing from listing: %+v", entries)
		}
		if err := alice.CommitDelete(ctx, key, file.Revision); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("DeferredDirectoryAndSymlink", func(t *testing.T) {
		const folder = "deferred-fixture"
		if err := alice.MakeDirectory(ctx, folder); err != nil {
			t.Fatal(err)
		}
		revision, err := alice.DirectoryRevision(ctx, folder)
		if err != nil || revision == "" {
			t.Fatalf("directory revision = %q, %v", revision, err)
		}
		if err := alice.RemoveDirectoryRevision(ctx, folder, "stale"); !errors.Is(err, storage.ErrFileChanged) {
			t.Fatalf("stale directory removal = %v", err)
		}
		if err := alice.RemoveDirectoryRevision(ctx, folder, revision); err != nil {
			t.Fatal(err)
		}
		const key = "deferred-link"
		if err := alice.CommitWrite(ctx, key, "", "deferred-link-file", false, strings.NewReader("file")); err != nil {
			t.Fatal(err)
		}
		file, err := alice.Stat(ctx, key)
		if err != nil {
			t.Fatal(err)
		}
		if err := alice.CommitSymlink(ctx, key, file.Revision, "deferred-link-replacement", []byte("../dependency")); err != nil {
			t.Fatal(err)
		}
		link, err := alice.Stat(ctx, key)
		if err != nil || !link.Symlink {
			t.Fatalf("staged link published as %+v, %v", link, err)
		}
		if err := alice.CommitDelete(ctx, key, link.Revision); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("DeferredQueuePreservesManagedRevision", func(t *testing.T) {
		const key = "deferred-revision"
		if err := alice.CommitWrite(ctx, key, "", "deferred-revision-original", false, strings.NewReader("original")); err != nil {
			t.Fatal(err)
		}
		original, err := alice.Stat(ctx, key)
		if err != nil {
			t.Fatal(err)
		}
		q, err := openTestQueue(t.TempDir(), alice)
		if err != nil {
			t.Fatal(err)
		}
		defer q.close()
		if err := q.configureDeferred(&DeferredRun{Automatic: true}); err != nil {
			t.Fatal(err)
		}
		if _, _, err := q.beginEdit(key); err != nil {
			t.Fatal(err)
		}
		draft, err := os.CreateTemp(t.TempDir(), "draft-*")
		if err != nil {
			t.Fatal(err)
		}
		defer draft.Close()
		if _, err := draft.WriteString("local edit"); err != nil {
			t.Fatal(err)
		}
		if _, err := q.save(key, original.Revision, "", draft); err != nil {
			t.Fatal(err)
		}
		q.endEdit(key)
		q.drain(ctx)
		if current, err := alice.Stat(ctx, key); err != nil || current.Revision != original.Revision {
			t.Fatalf("held write changed the managed file: %+v, %v", current, err)
		}
		if err := alice.CommitWrite(ctx, key, original.Revision, "deferred-revision-external", false, strings.NewReader("external")); err != nil {
			t.Fatal(err)
		}
		if err := q.authorizeSettled(time.Now().Add(uploadSettleDelay), nil); err != nil {
			t.Fatal(err)
		}
		q.drain(ctx)
		local, job, err := q.localFile(key)
		if err != nil {
			t.Fatal(err)
		}
		defer local.Close()
		data, err := io.ReadAll(local)
		if err != nil || !job.Blocked || string(data) != "local edit" {
			t.Fatalf("conflict did not retain the staged write: %+v, %q, %v", job, data, err)
		}
		current, err := alice.Stat(ctx, key)
		if err != nil {
			t.Fatal(err)
		}
		remoteData := make([]byte, len("external"))
		if n, err := alice.ReadRange(ctx, current, 0, remoteData); err != nil || n != len(remoteData) || string(remoteData) != "external" {
			t.Fatalf("managed file overwritten after conflict: %q, %d, %v", remoteData, n, err)
		}
		if err := alice.CommitDelete(ctx, key, current.Revision); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("DeferredSuccessorUsesManagedCommitReceipt", func(t *testing.T) {
		const key = "deferred-managed-successor"
		q, err := openTestQueue(t.TempDir(), alice)
		if err != nil {
			t.Fatal(err)
		}
		defer q.close()
		if err := q.configureDeferred(&DeferredRun{Automatic: true}); err != nil {
			t.Fatal(err)
		}
		first := stageTestWrite(t, q, key, "", "first")
		if err := q.record(first); err != nil {
			t.Fatal(err)
		}
		if err := q.authorizeSettled(time.Now().Add(uploadSettleDelay), nil); err != nil {
			t.Fatal(err)
		}
		previous, observed, err := q.beginEdit(key)
		if err != nil || observed.ID != first.ID {
			t.Fatalf("reopen authorized snapshot: %+v, %v", observed, err)
		}
		previous.Close()
		draft, err := os.CreateTemp(t.TempDir(), "draft-*")
		if err != nil {
			t.Fatal(err)
		}
		defer draft.Close()
		if _, err := draft.WriteString("second"); err != nil {
			t.Fatal(err)
		}
		if _, err := q.save(key, observed.Revision, observed.ID, draft); err != nil {
			t.Fatal(err)
		}
		q.endEdit(key)
		if err := q.process(ctx, first.ID); err != nil {
			t.Fatal(err)
		}
		confirmed, err := alice.CommitRevision(ctx, key, first.ID, false)
		if err != nil || confirmed == "" {
			t.Fatalf("managed commit receipt = %q, %v", confirmed, err)
		}
		if successor, exists := q.pending(key); !exists || successor.After != "" || successor.Revision != confirmed {
			t.Fatalf("successor did not receive the managed revision: %+v", successor)
		}
		if err := q.authorizeSettled(time.Now().Add(uploadSettleDelay), nil); err != nil {
			t.Fatal(err)
		}
		q.drain(ctx)
		current, err := alice.Stat(ctx, key)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := alice.CommitRevision(ctx, key, first.ID, false); !errors.Is(err, storage.ErrFileChanged) {
			t.Fatalf("superseded commit was incorrectly accepted: %v", err)
		}
		data := make([]byte, len("second"))
		if n, err := alice.ReadRange(ctx, current, 0, data); err != nil || n != len(data) || string(data) != "second" {
			t.Fatalf("managed successor = %q, %d, %v", data, n, err)
		}
		if err := alice.CommitDelete(ctx, key, current.Revision); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("Dashboard Trash", func(t *testing.T) {
		const folder = ".Trashes/501/trashed"
		const file = folder + "/clip.png"
		if err := alice.CommitWrite(ctx, file, "", "trash-fixture", false, strings.NewReader("fixture")); err != nil {
			t.Fatal(err)
		}
		preview := request(reader, http.MethodGet, "preview", url.Values{"path": {file}})
		if data, err := io.ReadAll(preview); err != nil || string(data) != "fixture" {
			t.Fatalf("Trash preview = %q, %v", data, err)
		}
		preview.Close()
		params := url.Values{"path": {folder}, "directory": {"true"}}
		if err := alice.MakeDirectory(ctx, "trashed"); err != nil {
			t.Fatal(err)
		}
		if _, err := alice.Request(ctx, http.MethodPost, "trash-item", params, nil); !errors.Is(err, fs.ErrExist) && !errors.Is(err, storage.ErrFileChanged) {
			t.Fatalf("restore over existing folder = %v", err)
		}
		if err := alice.RemoveDirectory(ctx, "trashed"); err != nil {
			t.Fatal(err)
		}
		request(alice, http.MethodPost, "trash-item", params).Close()
		if _, err := alice.Stat(ctx, "trashed/clip.png"); err != nil {
			t.Fatal(err)
		}
		for _, parent := range []string{".Trashes", ".Trashes/501"} {
			if err := alice.MakeDirectory(ctx, parent); err != nil {
				t.Fatal(err)
			}
		}
		if err := alice.RenameDirectory(ctx, "trashed", folder); err != nil {
			t.Fatal(err)
		}
		request(alice, http.MethodDelete, "trash-item", params).Close()
		for _, parent := range []string{".Trashes/501", ".Trashes"} {
			if err := alice.RemoveDirectory(ctx, parent); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := alice.Stat(ctx, file); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("permanently deleted file stat = %v", err)
		}
	})

	const nested = "résumé/notes.txt"
	if err := alice.CommitWrite(ctx, nested, "", "nested", false, strings.NewReader("nested")); err != nil {
		t.Fatal(err)
	}
	entries, err := alice.ReadDir(ctx, "résumé")
	if err != nil || len(entries) != 1 || entries[0].Name != "notes.txt" {
		t.Fatalf("nested listing: %+v, %v", entries, err)
	}
	download := request(reader, http.MethodGet, "download", url.Values{"path": {nested}})
	if data, err := io.ReadAll(download); err != nil || string(data) != "nested" {
		t.Fatalf("read-only download = %q, %v", data, err)
	}

	for _, collision := range []string{"résumé", nested + "/child.txt"} {
		if err := alice.CommitWrite(ctx, collision, "", "collision", false, strings.NewReader("denied")); !errors.Is(err, storage.ErrFileChanged) {
			t.Fatalf("file/directory collision at %q: %v", collision, err)
		}
	}
	nestedFile, err := alice.Stat(ctx, nested)
	if err != nil {
		t.Fatal(err)
	}
	if err := alice.CommitDelete(ctx, nested, nestedFile.Revision); err != nil {
		t.Fatal(err)
	}
	if err := alice.CommitWrite(ctx, "report.txt", "", "initial", false, strings.NewReader("initial")); err != nil {
		t.Fatal(err)
	}
	base := assertCurrent(bob, "initial")
	assertCurrent(alice, "initial")
	stage := func(c *managed.Client, text string) (*writeQueue, writeJob) {
		t.Helper()
		if err := c.CheckAccess(ctx); err != nil || !c.WritableMount() {
			t.Fatalf("writer permissions: %v", err)
		}
		q, err := openTestQueue(t.TempDir(), c)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(q.close)
		job := stageTestWrite(t, q, base.Key, base.Revision, text)
		if err := q.enqueue(job); err != nil {
			t.Fatal(err)
		}
		queued, ok := q.pending(base.Key)
		if !ok {
			t.Fatal("save was not staged")
		}
		return q, queued
	}
	aliceQueue, aliceJob := stage(alice, "Alice's edit")
	bobQueue, bobJob := stage(bob, "Bob's edit")
	if err := aliceQueue.process(ctx, aliceJob.ID); err != nil {
		t.Fatal(err)
	}
	if err := bobQueue.process(ctx, bobJob.ID); !errors.Is(err, storage.ErrFileChanged) {
		t.Fatalf("Bob save: %v", err)
	}
	assertCurrent(reader, "Alice's edit")
	pending, ok := bobQueue.jobs[bobJob.ID]
	body, err := os.ReadFile(filepath.Join(bobQueue.dir, pending.Body))
	if !ok || !pending.Blocked || err != nil || string(body) != "Bob's edit" {
		t.Fatalf("conflicted edit = %q, blocked = %t, err = %v", body, pending.Blocked, err)
	}
	if len(contents) != 1 {
		t.Fatalf("expected only current contents, got %d", len(contents))
	}
	export := tar.NewReader(request(reader, http.MethodGet, "export", nil))
	header, err := export.Next()
	if err != nil || header.Name != base.Key {
		t.Fatalf("export header: %v, %v", header, err)
	}
	exported, err := io.ReadAll(export)
	if err != nil || string(exported) != "Alice's edit" {
		t.Fatalf("export body: %q, %v", exported, err)
	}
	request(alice, http.MethodPost, "revoke", url.Values{"email": {bobEmail}})
	if _, err := bob.Stat(ctx, base.Key); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("revoked member stat: %v", err)
	}
	setHistory := func(owner *managed.Client, policy string) {
		t.Helper()
		response, err := owner.Request(ctx, http.MethodPut, "history", nil, strings.NewReader(policy))
		if err != nil {
			t.Fatal(err)
		}
		response.Close()
	}
	assertHistory := func(c *managed.Client, enabled bool, bytes, count int64) {
		t.Helper()
		var settings struct {
			Enabled          bool
			RetainedBytes    int64
			RetainedVersions int64
		}
		err := json.NewDecoder(request(c, http.MethodGet, "history", nil)).Decode(&settings)
		if err != nil || settings.Enabled != enabled || settings.RetainedBytes != bytes || settings.RetainedVersions != count {
			t.Fatalf("history settings = %+v, %v", settings, err)
		}
	}
	assertHistory(alice, false, 0, 0)
	if _, err := reader.Request(ctx, http.MethodPut, "history", nil, strings.NewReader(`{"enabled":false}`)); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("reader changed history: %v", err)
	}
	setHistory(alice, `{"enabled":true,"maxAgeDays":30,"maxVersions":1}`)
	previous := assertCurrent(alice, "Alice's edit")
	if err := alice.CommitWrite(ctx, base.Key, previous.Revision, "history-edit", false, strings.NewReader("replacement")); err != nil {
		t.Fatal(err)
	}
	assertHistory(alice, true, previous.Size, 1)
	assertVersion := func(c *managed.Client, revision string) {
		t.Helper()
		var versions []struct{ Revision string }
		err := json.NewDecoder(request(c, http.MethodGet, "versions", url.Values{"path": {base.Key}})).Decode(&versions)
		if err != nil || len(versions) != 1 || versions[0].Revision != revision {
			t.Fatalf("history versions = %+v, %v", versions, err)
		}
	}
	assertVersion(reader, previous.Revision)
	replacement := assertCurrent(alice, "replacement")
	restoreVersion := url.Values{"path": {base.Key}, "version": {previous.Revision}, "revision": {replacement.Revision}}
	if _, err := reader.Request(ctx, http.MethodPost, "restore", restoreVersion, nil); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("reader restored history: %v", err)
	}
	restoreVersion.Set("revision", base.Revision)
	if _, err := alice.Request(ctx, http.MethodPost, "restore", restoreVersion, nil); !errors.Is(err, storage.ErrFileChanged) {
		t.Fatalf("restore with stale base: %v", err)
	}
	restoreVersion.Set("revision", replacement.Revision)
	request(alice, http.MethodPost, "restore", restoreVersion)
	newRevision := assertCurrent(alice, "Alice's edit").Revision
	if newRevision == previous.Revision || newRevision == replacement.Revision || len(contents) != 2 {
		t.Fatalf("restore revision = %s, storage objects = %d", newRevision, len(contents))
	}
	assertVersion(alice, replacement.Revision)
	if err := alice.MakeDirectory(ctx, "empty"); err != nil {
		t.Fatal(err)
	}
	const directoryCommit = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	if err := alice.CommitDirectory(ctx, "empty/nested", directoryCommit, false); err != nil {
		t.Fatal(err)
	}
	if err := alice.CommitDirectory(ctx, "empty/nested", directoryCommit, true); err != nil {
		t.Fatalf("replay directory creation: %v", err)
	}
	if err := alice.CommitDirectory(ctx, "empty/nested", "BCDEFGHIJKLMNOPQRSTUVWXYZA", false); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("competing directory creation: %v", err)
	}
	if err := alice.RemoveDirectory(ctx, "empty"); !errors.Is(err, storage.ErrDirectoryNotEmpty) {
		t.Fatalf("remove populated directory: %v", err)
	}
	if err := alice.RenameDirectory(ctx, "empty", "renamed"); err != nil {
		t.Fatal(err)
	}
	if err := alice.RemoveDirectory(ctx, "renamed/nested"); err != nil {
		t.Fatal(err)
	}
	if err := alice.CommitWrite(ctx, "rename-source/file.txt", "", "directory-test", false, strings.NewReader("contents")); err != nil {
		t.Fatal(err)
	}
	beforeMove, err := alice.Stat(ctx, "rename-source/file.txt")
	if err != nil {
		t.Fatal(err)
	}
	if err := alice.MakeDirectory(ctx, "rename-dest"); err != nil {
		t.Fatal(err)
	}
	if err := alice.RenameDirectory(ctx, "rename-source", "rename-dest"); err != nil {
		t.Fatal(err)
	}
	afterMove, err := alice.Stat(ctx, "rename-dest/file.txt")
	if err != nil || afterMove.Revision != beforeMove.Revision {
		t.Fatalf("moved file revision = %q, err = %v", afterMove.Revision, err)
	}
	if _, err := alice.Stat(ctx, "rename-source/file.txt"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("stat old path: %v", err)
	}

	if err := alice.MoveFile(ctx, afterMove, "rename-dest/file2.txt", "stale-destination"); !errors.Is(err, storage.ErrFileChanged) {
		t.Fatalf("move with stale destination: %v", err)
	}
	if err := alice.MoveFile(ctx, afterMove, "rename-dest/file2.txt", ""); err != nil {
		t.Fatal(err)
	}
	moved, err := alice.Stat(ctx, "rename-dest/file2.txt")
	if err != nil || moved.Revision != afterMove.Revision || moved.Size != afterMove.Size {
		t.Fatalf("metadata-only file move = %+v, %v", moved, err)
	}
	if _, err := alice.Stat(ctx, "rename-dest/file.txt"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("stat previous file path: %v", err)
	}
	if err := alice.MoveFile(ctx, afterMove, "rename-dest/file3.txt", ""); !errors.Is(err, storage.ErrFileChanged) {
		t.Fatalf("move with stale source: %v", err)
	}

	backup := request(admin, http.MethodGet, "backup", nil)
	target := testConfig("FREESYNC_TEST_RESTORE_DB", "restored.sqlite")
	restoredContents := make(managedTestContents)
	if err := managed.Restore(ctx, target, restoredContents, backup); err != nil {
		t.Fatal(err)
	}
	retry := request(admin, http.MethodGet, "backup", nil)
	if err := managed.Restore(ctx, database.Config{Type: database.SQLite, Address: filepath.Join(t.TempDir(), "retry.sqlite")}, restoredContents, retry); err != nil {
		t.Fatalf("restore with matching contents already uploaded: %v", err)
	}
	restored := serve(target, restoredContents)
	restoredAccount, restoredAlice := login(restored, aliceEmail)
	if restoredAccount != aliceAccount {
		t.Fatalf("restored owner mismatch: %+v", restoredAccount)
	}
	if err := restoredAlice.RemoveDirectory(ctx, "renamed"); err != nil {
		t.Fatalf("remove restored empty directory: %v", err)
	}
	request(restoredAlice, http.MethodGet, "members", nil)
	current := assertCurrent(restoredAlice, "Alice's edit")
	if current.Revision == base.Revision {
		t.Fatal("save did not advance revision")
	}
	_, restoredBob := login(restored, bobEmail)
	if err := restoredBob.CheckAccess(ctx); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("revoked member access: %v", err)
	}
	_, restoredReader := login(restored, readerEmail)
	if err := restoredReader.CheckAccess(ctx); err != nil || restoredReader.WritableMount() {
		t.Fatalf("restored reader permissions: %v", err)
	}
	assertHistory(restoredAlice, true, replacement.Size, 1)
	assertVersion(restoredAlice, replacement.Revision)
	setHistory(restoredAlice, `{"enabled":false}`)
	assertHistory(restoredAlice, false, 0, 0)
	if len(restoredContents) != 2 {
		t.Fatalf("disabling history left %d storage objects", len(restoredContents))
	}

	// Move a retained version past its age limit without waiting for the clock.
	db, err := database.Open(ctx, source)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	q := database.NewManagedQueries(db, source.Type)
	if err := q.DeleteManagedVersion(ctx, replacement.Revision); err != nil {
		t.Fatal(err)
	}
	retired := time.Now().UTC().AddDate(0, 0, -31).UnixNano()
	if err := q.InsertManagedVersion(ctx, "team", base.Key, replacement.Revision, replacement.Size, replacement.LastModified.UnixNano(), retired); err != nil {
		t.Fatal(err)
	}
	assertHistory(alice, true, 0, 0)
	expired := url.Values{"path": {base.Key}, "version": {replacement.Revision}, "revision": {newRevision}}
	if _, err := alice.Request(ctx, http.MethodPost, "restore", expired, nil); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("restore of expired version: %v", err)
	}
	setHistory(alice, `{"enabled":true,"maxAgeDays":30,"maxVersions":1}`)
	if len(contents) != 2 {
		t.Fatalf("expiring history left %d storage objects", len(contents))
	}

	const largeKey = "large"
	original := strings.Repeat("a", int(2*chunks.BlockSize))
	if err := alice.CommitWrite(ctx, largeKey, "", "large-create", false, strings.NewReader(original)); err != nil {
		t.Fatal(err)
	}
	large, err := alice.Stat(ctx, largeKey)
	if err != nil {
		t.Fatal(err)
	}
	patch := managed.Patch{
		Size: large.Size, Preserved: large.Size,
		Edits: []chunks.Edit{{Offset: chunks.BlockSize - 1, Data: []byte("bc")}},
	}
	if err := alice.CommitPatch(ctx, largeKey, large.Revision, "large-patch", patch); err != nil {
		t.Fatal(err)
	}
	if err := alice.CommitPatch(ctx, largeKey, large.Revision, "large-patch", patch); err != nil {
		t.Fatalf("replaying the patch: %v", err)
	}
	if err := alice.CommitPatch(ctx, largeKey, large.Revision, "stale-patch", patch); !errors.Is(err, storage.ErrFileChanged) {
		t.Fatalf("stale patch: %v", err)
	}
	assertLarge := func(c *managed.Client) {
		t.Helper()
		current, err := c.Stat(ctx, largeKey)
		if err != nil {
			t.Fatal(err)
		}
		var result [4]byte
		if n, err := c.ReadRange(ctx, current, chunks.BlockSize-2, result[:]); err != nil || n != len(result) || string(result[:]) != "abca" {
			t.Fatalf("read patched range: %q (%d bytes, %v)", result, n, err)
		}
	}
	assertLarge(alice)
	largeBackup := request(admin, http.MethodGet, "backup", nil)
	largeTarget := database.Config{Type: database.SQLite, Address: filepath.Join(t.TempDir(), "large.sqlite")}
	largeContents := make(managedTestContents)
	if err := managed.Restore(ctx, largeTarget, largeContents, largeBackup); err != nil {
		t.Fatal(err)
	}
	_, largeRestored := login(serve(largeTarget, largeContents), aliceEmail)
	assertLarge(largeRestored)

	const replacementKey = "footage"
	sourceBytes := make([]byte, 16<<20)
	rand.New(rand.NewSource(43)).Read(sourceBytes)
	if err := alice.CheckAccess(ctx); err != nil {
		t.Fatal(err)
	}
	progress := func(want int64) func(int64, int64) {
		t.Helper()
		return func(sent, total int64) {
			if total != want || sent > total {
				t.Errorf("upload progress %d/%d bytes, expected total %d", sent, total, want)
			}
		}
	}
	if err := alice.CommitReplacement(ctx, replacementKey, "", "cdc-new", bytes.NewReader(sourceBytes), progress(int64(len(sourceBytes)))); err != nil {
		t.Fatal(err)
	}
	footage, err := alice.Stat(ctx, replacementKey)
	if err != nil {
		t.Fatal(err)
	}
	changed := append([]byte("inserted header"), sourceBytes...)
	var sent, total int64
	record := func(current, expected int64) { sent, total = current, expected }
	if err := alice.CommitReplacement(ctx, replacementKey, footage.Revision, "cdc-edit", bytes.NewReader(changed), record); err != nil {
		t.Fatal(err)
	}
	if sent != total || total <= 0 || total >= int64(len(changed))/2 {
		t.Fatalf("replacement uploaded %d/%d bytes for a %d-byte file", sent, total, len(changed))
	}
	if err := alice.CommitReplacement(ctx, replacementKey, footage.Revision, "cdc-edit", bytes.NewReader(changed), func(int64, int64) {
		t.Error("retry of a committed replacement attempted to send a payload")
	}); err != nil {
		t.Fatalf("retrying replacement: %v", err)
	}
	if err := alice.CommitReplacement(ctx, replacementKey, footage.Revision, "cdc-stale", bytes.NewReader(changed), nil); !errors.Is(err, storage.ErrFileChanged) {
		t.Fatalf("stale replacement: %v", err)
	}
	footage, err = alice.Stat(ctx, replacementKey)
	if err != nil {
		t.Fatal(err)
	}
	reloaded := make([]byte, len(changed))
	if n, err := alice.ReadRange(ctx, footage, 0, reloaded); err != nil || n != len(changed) || !bytes.Equal(changed, reloaded) {
		t.Fatalf("read replacement returned %d bytes, %v", n, err)
	}

}
