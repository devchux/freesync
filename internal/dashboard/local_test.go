package dashboard

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"io/fs"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/devchux/freesync/internal/cache"
	"github.com/devchux/freesync/internal/database"
	"github.com/devchux/freesync/internal/drive"
	"github.com/devchux/freesync/internal/managed"
)

func TestLocalDashboardWorkflows(t *testing.T) {
	var providerMu sync.Mutex
	objects := make(map[string][]byte)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		providerMu.Lock()
		defer providerMu.Unlock()
		if r.Method == http.MethodGet && r.URL.Query().Get("list-type") == "2" {
			w.Header().Set("Content-Type", "application/xml")
			fmt.Fprint(w, "<ListBucketResult><IsTruncated>false</IsTruncated>")
			if strings.HasPrefix(r.URL.Path, "/browse-bucket") && strings.HasPrefix("reports/june.txt", r.URL.Query().Get("prefix")) {
				fmt.Fprint(w, "<Contents><Key>reports/june.txt</Key><Size>12</Size></Contents>")
			}
			for path, data := range objects {
				key, ok := strings.CutPrefix(path, strings.TrimRight(r.URL.Path, "/")+"/")
				if ok && strings.HasPrefix(key, r.URL.Query().Get("prefix")) {
					fmt.Fprint(w, "<Contents><Key>")
					_ = xml.EscapeText(w, []byte(key))
					fmt.Fprintf(w, "</Key><Size>%d</Size></Contents>", len(data))
				}
			}
			fmt.Fprint(w, "</ListBucketResult>")
			return
		}
		switch r.Method {
		case http.MethodPost:
			var batch struct {
				Objects []struct{ Key string } `xml:"Object"`
			}
			if !r.URL.Query().Has("delete") || xml.NewDecoder(r.Body).Decode(&batch) != nil || len(batch.Objects) == 0 {
				t.Errorf("invalid batch delete request: %s", r.URL)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			for _, object := range batch.Objects {
				delete(objects, strings.TrimRight(r.URL.Path, "/")+"/"+object.Key)
			}
			w.Header().Set("Content-Type", "application/xml")
			fmt.Fprint(w, "<DeleteResult/>")
		case http.MethodPut:
			if _, exists := objects[r.URL.Path]; exists && r.Header.Get("If-None-Match") == "*" {
				w.WriteHeader(http.StatusPreconditionFailed)
				return
			}
			data, err := io.ReadAll(r.Body)
			if err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			objects[r.URL.Path] = data
			w.WriteHeader(http.StatusOK)
		case http.MethodDelete:
			delete(objects, r.URL.Path)
			w.WriteHeader(http.StatusNoContent)
		case http.MethodGet, http.MethodHead:
			if data, ok := objects[r.URL.Path]; ok {
				w.Header().Set("ETag", `"test-revision"`)
				http.ServeContent(w, r, "test.txt", time.Unix(1, 0), bytes.NewReader(data))
			} else {
				w.WriteHeader(http.StatusNotFound)
			}
		default:
			t.Errorf("unexpected object storage request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer provider.Close()
	t.Setenv("AWS_REQUEST_CHECKSUM_CALCULATION", "WHEN_REQUIRED")
	t.Setenv("AWS_REGION", "us-east-1")
	t.Setenv("AWS_ACCESS_KEY_ID", "test-key")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test-secret")
	t.Setenv("AWS_ENDPOINT_URL_S3", provider.URL)

	dir := t.TempDir()
	ctx, cancel := context.WithCancel(context.Background())
	storage, host := localServices(ctx, dir)
	mounted := make(chan *drive.WriteConfig, 1)
	releaseUnmount := make(chan struct{}, 1)
	storage.mountDrive = func(ctx context.Context, remote drive.MountStorage, writes *drive.WriteConfig, _ cache.Config, ready func(string)) error {
		if _, err := remote.ReadDir(ctx, ""); err != nil {
			return err
		}
		ready("/test-mounted-drive")
		mounted <- writes
		<-ctx.Done()
		select {
		case <-releaseUnmount:
		case <-host.ctx.Done():
		}
		return ctx.Err()
	}
	ui := httptest.NewServer(localRoutes(storage, host))
	defer func() {
		cancel()
		ui.Close()
		host.wait()
		storage.mu.Lock()
		done := storage.done
		storage.mu.Unlock()
		if done != nil {
			<-done
		}
	}()
	client := ui.Client()
	client.Timeout = 10 * time.Second

	request := func(method, path, contentType string, body io.Reader, want int, origin string) []byte {
		t.Helper()
		req, err := http.NewRequest(method, ui.URL+path, body)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", origin)
		req.Header.Set("Content-Type", contentType)
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != want {
			t.Fatalf("%s %s: status %d, want %d, %q (%v)", method, path, res.StatusCode, want, data, err)
		}
		return data
	}
	jsonRequest := func(method, path string, payload any, want int) []byte {
		t.Helper()
		body, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		return request(method, path, "application/json", bytes.NewReader(body), want, ui.URL)
	}
	for name, bucket := range map[string]string{"Browse": "browse-bucket", "Host": "host-bucket", "Restore": "restore-bucket"} {
		jsonRequest("POST", "/api/direct/connections", map[string]any{
			"name": name, "settings": map[string]any{"provider": "s3", "s3": map[string]string{"bucket": bucket}},
		}, 201)
	}
	root := jsonRequest("POST", "/api/direct/browse", map[string]string{"connectionId": connectionID("Browse")}, 200)
	if !strings.Contains(string(root), `"name":"reports","directory":true`) {
		t.Fatalf("unexpected root listing: %s", root)
	}
	folderEndpoint := "/api/direct/folders"
	folderInput := map[string]string{"connectionId": connectionID("Browse"), "folder": "reports", "name": "Invoices"}
	jsonRequest("POST", folderEndpoint, folderInput, 201)
	jsonRequest("POST", folderEndpoint, folderInput, 409)
	inventoryEndpoint := "/api/direct/connections/" + connectionID("Browse") + "/inventory"
	inventory := jsonRequest("POST", inventoryEndpoint, map[string]string{}, 200)
	for _, want := range []string{`"path":"reports/Invoices","directory":true`, `"path":"reports/june.txt","directory":false,"size":12`} {
		if !strings.Contains(string(inventory), want) {
			t.Fatalf("inventory missing %s: %s", want, inventory)
		}
	}
	t.Run("Trash inventory and deletion", func(t *testing.T) {
		connection := connectionID("Browse")
		if empty := jsonRequest("POST", inventoryEndpoint, map[string]bool{"trash": true}, 200); strings.TrimSpace(string(empty)) != "[]" {
			t.Fatalf("empty Trash inventory: %s", empty)
		}
		providerMu.Lock()
		objects["/browse-bucket/.Trashes/501/deleted/fixture.txt"] = []byte("delete me")
		objects["/browse-bucket/.Trashes/notes/keep.txt"] = []byte("keep me")
		providerMu.Unlock()
		listing := jsonRequest("POST", inventoryEndpoint, map[string]bool{"trash": true}, 200)
		if !strings.Contains(string(listing), ".Trashes/501/deleted/fixture.txt") ||
			strings.Contains(string(listing), "reports/") || strings.Contains(string(listing), "keep.txt") {
			t.Fatalf("unexpected Trash inventory: %s", listing)
		}
		jsonRequest("DELETE", "/api/direct/files", map[string]any{
			"connectionId": connection, "path": ".Trashes/501/deleted", "directory": true,
		}, 204)
		if empty := jsonRequest("POST", inventoryEndpoint, map[string]bool{"trash": true}, 200); strings.TrimSpace(string(empty)) != "[]" {
			t.Fatalf("Trash inventory after permanent deletion: %s", empty)
		}
		providerMu.Lock()
		defer providerMu.Unlock()
		if _, exists := objects["/browse-bucket/.Trashes/notes/keep.txt"]; !exists {
			t.Fatal("permanent deletion removed an unrelated object")
		}
	})
	folderInput["name"] = "../outside"
	jsonRequest("POST", folderEndpoint, folderInput, 400)

	upload := func(origin, contents string, want int) {
		t.Helper()
		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		for key, value := range map[string]string{"connectionId": connectionID("Browse"), "folder": "reports/Invoices"} {
			if err := writer.WriteField(key, value); err != nil {
				t.Fatal(err)
			}
		}
		part, err := writer.CreateFormFile("file", "invoice.txt")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(part, contents); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		request("POST", "/api/direct/files", writer.FormDataContentType(), &body, want, origin)
	}
	upload("https://example.com", "rejected", 403)
	upload(ui.URL, "invoice contents", 201)
	upload(ui.URL, "replacement", 409)
	listing := jsonRequest("POST", "/api/direct/browse", map[string]string{
		"connectionId": connectionID("Browse"), "folder": "reports/Invoices",
	}, 200)
	if !strings.Contains(string(listing), `"name":"invoice.txt","directory":false,"size":16`) {
		t.Fatalf("unexpected upload listing: %s", listing)
	}
	{
		transferURL := func(key string, directory, preview bool) string {
			t.Helper()
			data := jsonRequest("POST", "/api/direct/files/transfer", map[string]any{
				"connectionId": connectionID("Browse"), "path": key, "directory": directory, "preview": preview,
			}, 201)
			var transfer struct{ URL string }
			if err := json.Unmarshal(data, &transfer); err != nil || transfer.URL == "" {
				t.Fatalf("invalid transfer response: %s (%v)", data, err)
			}
			return transfer.URL
		}
		fileURL := transferURL("reports/Invoices/invoice.txt", false, false)
		if got := request("GET", fileURL, "", nil, 200, ""); string(got) != "invoice contents" {
			t.Fatalf("unexpected file download: %q", got)
		}
		request("GET", fileURL, "", nil, 404, "")
		zipData := request("GET", transferURL("reports/Invoices", true, false), "", nil, 200, "")
		archive, err := zip.NewReader(bytes.NewReader(zipData), int64(len(zipData)))
		if err != nil {
			t.Fatal(err)
		}
		if len(archive.File) != 2 || archive.File[0].Name != "Invoices/" || archive.File[1].Name != "Invoices/invoice.txt" {
			t.Fatalf("unexpected ZIP entries: %+v", archive.File)
		}
		providerMu.Lock()
		objects["/browse-bucket/clip.webm"] = []byte("mock video")
		providerMu.Unlock()
		for _, sample := range []struct {
			key, byteRange, mime, contents string
		}{
			{"clip.webm", "bytes=5-9", "video/webm", "video"},
			{"reports/Invoices/invoice.txt", "bytes=0-6", "application/octet-stream", "invoice"},
		} {
			previewRequest, err := http.NewRequest("GET", ui.URL+transferURL(sample.key, false, true), nil)
			if err != nil {
				t.Fatal(err)
			}
			previewRequest.Header.Set("Range", sample.byteRange)
			previewResponse, err := client.Do(previewRequest)
			if err != nil {
				t.Fatal(err)
			}
			previewBytes, err := io.ReadAll(previewResponse.Body)
			previewResponse.Body.Close()
			if err != nil || previewResponse.StatusCode != 206 || previewResponse.Header.Get("Content-Type") != sample.mime || string(previewBytes) != sample.contents {
				t.Fatalf("unexpected preview range for %s: %d %q (%v)", sample.key, previewResponse.StatusCode, previewBytes, err)
			}
		}
		jsonRequest("DELETE", "/api/direct/files", map[string]any{
			"connectionId": connectionID("Browse"), "path": "reports/Invoices", "directory": true,
		}, 204)
		jsonRequest("DELETE", "/api/direct/files", map[string]any{
			"connectionId": connectionID("Browse"), "path": "clip.webm",
		}, 204)
		providerMu.Lock()
		_, invoiceExists := objects["/browse-bucket/reports/Invoices/invoice.txt"]
		_, folderExists := objects["/browse-bucket/reports/Invoices/"]
		_, videoExists := objects["/browse-bucket/clip.webm"]
		providerMu.Unlock()
		if invoiceExists || folderExists || videoExists {
			t.Fatal("a deleted item remains in storage")
		}
	}
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewNRGBA(image.Rect(0, 0, 480, 240))); err != nil {
		t.Fatal(err)
	}
	providerMu.Lock()
	objects["/browse-bucket/preview.png"] = picture.Bytes()
	objects["/browse-bucket/invalid.png"] = []byte("<html>invalid image</html>")
	providerMu.Unlock()
	previewPath := "/api/direct/files/preview"
	request("POST", previewPath, "application/json", strings.NewReader(`{}`), 403, "https://example.com")
	previewInput := map[string]string{"connectionId": connectionID("Browse"), "path": "preview.png"}
	thumbnail := jsonRequest("POST", previewPath, previewInput, 200)
	resized, err := png.DecodeConfig(bytes.NewReader(thumbnail))
	if err != nil || resized.Width != 192 || resized.Height != 96 {
		t.Fatalf("expected a 192×96 PNG preview, got %+v (%v)", resized, err)
	}
	previewInput["path"] = "invalid.png"
	jsonRequest("POST", previewPath, previewInput, 415)
	previewInput["path"] = "../preview.png"
	jsonRequest("POST", previewPath, previewInput, 400)

	folder := jsonRequest("POST", "/api/direct/browse", map[string]string{"connectionId": connectionID("Browse"), "folder": "reports"}, 200)
	if !strings.Contains(string(folder), `"name":"june.txt","directory":false,"size":12`) {
		t.Fatalf("unexpected folder listing: %s", folder)
	}

	request("GET", "/api/local/scanner", "", nil, 404, ui.URL)

	settings := hostSettings{
		ConnectionID: connectionID("Host"),
		Database:     database.Config{Type: database.SQLite, Address: filepath.Join(dir, "host.sqlite")},
		PublicURL:    "https://drives.example.com",
	}
	unavailable := settings
	unavailable.ConnectionID = "missing"
	if body := jsonRequest("POST", "/api/local/host", unavailable, 422); !strings.Contains(string(body), "access storage") {
		t.Fatalf("expected a storage error, got %s", body)
	}
	invalidDatabase := settings
	invalidDatabase.Database.Address = dir
	if body := jsonRequest("POST", "/api/local/host", invalidDatabase, 422); !strings.Contains(string(body), "initialize the database") {
		t.Fatalf("expected a database error, got %s", body)
	}
	busyPort := settings
	busyPort.Port = ui.Listener.Addr().(*net.TCPAddr).Port
	if body := jsonRequest("POST", "/api/local/host", busyPort, 422); !strings.Contains(string(body), "different port") {
		t.Fatalf("expected a port error, got %s", body)
	}
	startHost := func(settings hostSettings) hostStatus {
		t.Helper()
		var status hostStatus
		data := jsonRequest("POST", "/api/local/host", settings, 202)
		if err := json.Unmarshal(data, &status); err != nil || status.State != "running" || status.LocalURL == "" {
			t.Fatalf("unexpected hosting status %s (%v)", data, err)
		}
		return status
	}
	server := startHost(settings)
	if server.PublicURL != settings.PublicURL {
		t.Fatalf("join address was not returned: %+v", server)
	}
	const email, password = "owner@example.com", "test-password-123"
	if err := managed.SignUp(ctx, server.LocalURL, "Drive Owner", email, password); err != nil {
		t.Fatal(err)
	}
	_, token, err := managed.Login(ctx, server.LocalURL, email, password)
	if err != nil {
		t.Fatal(err)
	}
	remote, err := managed.NewClient(server.LocalURL, "team", token)
	if err != nil {
		t.Fatal(err)
	}
	response, err := remote.Request(ctx, http.MethodPost, "create", url.Values{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	response.Close()

	const invitedEmail = "invitee@example.com"
	params := url.Values{"email": {invitedEmail}, "write": {"true"}}
	response, err = remote.Request(ctx, http.MethodPost, "invite-links", params, nil)
	if err != nil {
		t.Fatal(err)
	}
	var invite struct{ Token string }
	if err := json.NewDecoder(response).Decode(&invite); err != nil || invite.Token == "" {
		t.Fatalf("expected invitation token: %v", err)
	}
	response.Close()
	claim := func(client *managed.Client) error {
		body, err := json.Marshal(invite)
		if err != nil {
			return err
		}
		response, err := client.Request(ctx, http.MethodPost, "claim-invite", nil, bytes.NewReader(body))
		if err == nil {
			response.Close()
		}
		return err
	}
	if err := claim(remote); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("an invitation accepted the wrong email: %v", err)
	}
	if err := managed.SignUp(ctx, server.LocalURL, "Invited User", invitedEmail, password); err != nil {
		t.Fatal(err)
	}
	_, inviteeToken, err := managed.Login(ctx, server.LocalURL, invitedEmail, password)
	if err != nil {
		t.Fatal(err)
	}
	invitee, err := managed.NewClient(server.LocalURL, "team", inviteeToken)
	if err != nil {
		t.Fatal(err)
	}
	if err := claim(invitee); err != nil {
		t.Fatalf("the invited account could not accept the link: %v", err)
	}
	if err := claim(invitee); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("a used invite link was accepted again: %v", err)
	}
	if err := invitee.CheckAccess(ctx); err != nil || !invitee.WritableMount() {
		t.Fatalf("the invited account did not receive write access: %v", err)
	}
	const contents = "File restored from the dashboard backup."
	if err := remote.CommitWrite(ctx, "test.txt", "", "", false, strings.NewReader(contents)); err != nil {
		t.Fatalf("could not seed a file for backup: %v", err)
	}

	mountInput := map[string]any{"server": server.LocalURL, "drive": "team", "email": email, "password": "wrong"}
	jsonRequest("POST", "/api/local/mount", mountInput, 422)
	mountInput["password"] = password
	mountInput["drive"] = "missing"
	jsonRequest("POST", "/api/local/mount", mountInput, 403)
	var authorization struct{ URL string }
	start := jsonRequest("POST", "/api/local/mount/authorize", map[string]string{"server": server.LocalURL, "drive": "team"}, 200)
	if err := json.Unmarshal(start, &authorization); err != nil {
		t.Fatal(err)
	}
	destination, err := url.Parse(authorization.URL)
	if err != nil || destination.Path != "/authorize" {
		t.Fatalf("expected the server authorization page, got %q (%v)", authorization.URL, err)
	}
	query := destination.Query()
	approve := func(challenge string, writable bool) string {
		t.Helper()
		payload, err := json.Marshal(map[string]any{"drive": "team", "challenge": challenge, "writable": writable})
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequest("POST", server.LocalURL+"/auth/mount/approve", bytes.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", server.LocalURL)
		req.AddCookie(&http.Cookie{Name: "freesync_session", Value: token})
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var approval struct{ Code string }
		if err := json.NewDecoder(res.Body).Decode(&approval); res.StatusCode != 200 || err != nil || approval.Code == "" {
			t.Fatalf("browser session could not authorize the mount: %d (%v)", res.StatusCode, err)
		}
		return approval.Code
	}
	code := approve(query.Get("challenge"), false)
	if _, _, err := managed.RedeemMount(ctx, server.LocalURL, code, "wrong-verifier"); err == nil {
		t.Fatal("authorization code accepted a different verifier")
	}
	completion := map[string]string{"state": query.Get("state"), "code": code}
	jsonRequest("POST", "/api/local/mount/complete", completion, 202)
	jsonRequest("POST", "/api/local/mount/complete", completion, 409)

	verifier := "test-verifier-for-scoped-authorization"
	code = approve(managed.MountChallenge(verifier), false)
	_, scopedToken, err := managed.RedeemMount(ctx, server.LocalURL, code, verifier)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := managed.RedeemMount(ctx, server.LocalURL, code, verifier); err == nil {
		t.Fatal("authorization code was redeemed twice")
	}
	scoped, err := managed.NewClient(server.LocalURL, "team", scopedToken)
	if err != nil {
		t.Fatal(err)
	}
	if err := scoped.CheckAccess(ctx); err != nil || scoped.WritableMount() {
		t.Fatalf("expected scoped read-only access, got %v", err)
	}
	if body, err := scoped.Request(ctx, "GET", "members", nil, nil); err == nil {
		body.Close()
		t.Fatal("mount credential could manage drive members")
	}
	otherDrive, err := managed.NewClient(server.LocalURL, "other", scopedToken)
	if err != nil {
		t.Fatal(err)
	}
	if err := otherDrive.CheckAccess(ctx); err == nil {
		t.Fatal("mount credential could access another drive")
	}
	select {
	case writes := <-mounted:
		if writes != nil {
			t.Fatal("expected the mount to be read-only by default")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("managed drive did not reach the mount adapter")
	}
	if status := jsonRequest("GET", "/api/local/mount", nil, 200); !strings.Contains(string(status), `"state":"mounted"`) {
		t.Fatalf("unexpected mount status %s", status)
	}

	request("DELETE", "/api/local/mount", "", nil, 403, "https://example.com")
	if status := jsonRequest("GET", "/api/local/mount", nil, 200); !strings.Contains(string(status), `"state":"mounted"`) {
		t.Fatalf("foreign origin changed the mount status: %s", status)
	}
	mountPath := "/api/local/mount"
	jsonRequest("DELETE", mountPath, nil, 202)
	if status := jsonRequest("GET", mountPath, nil, 200); !strings.Contains(string(status), `"state":"stopping"`) {
		t.Fatalf("expected a stopping mount, got %s", status)
	}
	directMount := map[string]string{"connectionId": connectionID("Host")}
	jsonRequest("POST", "/api/direct/mount", directMount, 409)
	releaseUnmount <- struct{}{}
	eventually(t, func() bool {
		return strings.Contains(string(jsonRequest("GET", mountPath, nil, 200)), `"state":"idle"`)
	})
	jsonRequest("DELETE", mountPath, nil, 204)
	checkWritableMount := func(endpoint string, start func()) string {
		t.Helper()
		start()
		var spool string
		select {
		case writes := <-mounted:
			if writes == nil || writes.Deferred == nil || !writes.Deferred.Automatic ||
				writes.SpoolDir == "" || writes.SyncStatus == nil || writes.OperationsReady == nil {
				t.Fatalf("%s did not enable shared writable mount features: %+v", endpoint, writes)
			}
			spool = writes.SpoolDir
			writes.SyncStatus("uploading")
		case <-time.After(5 * time.Second):
			t.Fatalf("%s did not reach the mount adapter", endpoint)
		}
		if status := jsonRequest("GET", mountPath, nil, 200); !strings.Contains(string(status), `"sync":"uploading"`) {
			t.Fatalf("%s did not surface sync status: %s", endpoint, status)
		}
		jsonRequest("DELETE", mountPath, nil, 202)
		releaseUnmount <- struct{}{}
		eventually(t, func() bool {
			return strings.Contains(string(jsonRequest("GET", mountPath, nil, 200)), `"state":"idle"`)
		})
		return spool
	}

	directSpool := checkWritableMount("direct mount", func() {
		jsonRequest("POST", "/api/direct/mount", map[string]any{
			"connectionId": directMount["connectionId"], "writable": true,
		}, 202)
	})
	managedSpool := checkWritableMount("self-hosted managed authorization", func() {
		var writableAuthorization struct{ URL string }
		start := jsonRequest("POST", "/api/local/mount/authorize", map[string]any{
			"server": server.LocalURL, "drive": "team", "writable": true,
		}, 200)
		if err := json.Unmarshal(start, &writableAuthorization); err != nil {
			t.Fatal(err)
		}
		destination, err := url.Parse(writableAuthorization.URL)
		if err != nil {
			t.Fatal(err)
		}
		query := destination.Query()
		if query.Get("write") != "true" {
			t.Fatalf("write access was lost during authorization: %s", destination)
		}
		code := approve(query.Get("challenge"), true)
		jsonRequest("POST", "/api/local/mount/complete", map[string]string{"state": query.Get("state"), "code": code}, 202)
	})
	if managedSpool == directSpool {
		t.Fatal("direct and managed mounts shared a spool")
	}

	requestBackup := func(endpoint, credential string) error {
		t.Helper()
		client, err := managed.NewClient(endpoint, "default", credential)
		if err != nil {
			t.Fatal(err)
		}
		body, err := client.Request(ctx, http.MethodGet, "backup", nil, nil)
		if err != nil {
			return err
		}
		defer body.Close()
		_, err = io.Copy(io.Discard, body)
		return err
	}
	tokenPath := "/api/local/host/backup-token"
	request("POST", tokenPath, "", nil, 403, "https://example.com")
	oldBackupToken := strings.TrimSpace(string(request("POST", tokenPath, "", nil, 200, ui.URL)))
	if err := requestBackup(server.LocalURL, oldBackupToken); err != nil {
		t.Fatalf("downloaded token could not authorize a backup: %v", err)
	}
	backupToken := strings.TrimSpace(string(request("POST", tokenPath, "", nil, 200, ui.URL)))
	if err := requestBackup(server.LocalURL, oldBackupToken); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("expected replaced token to be rejected, got %v", err)
	}
	if err := requestBackup(server.LocalURL, backupToken); err != nil {
		t.Fatalf("replacement token could not authorize a backup: %v", err)
	}

	request("POST", "/api/local/host/backup", "", nil, 403, "https://example.com")
	archive := request("POST", "/api/local/host/backup", "", nil, 200, ui.URL)
	jsonRequest("DELETE", "/api/local/host", nil, 202)
	eventually(t, func() bool {
		return strings.Contains(string(jsonRequest("GET", "/api/local/host", nil, 200)), `"state":"idle"`)
	})
	restore := func(target hostSettings, want int) {
		t.Helper()
		var upload bytes.Buffer
		writer := multipart.NewWriter(&upload)
		values, err := json.Marshal(target)
		if err != nil {
			t.Fatal(err)
		}
		if err := writer.WriteField("settings", string(values)); err != nil {
			t.Fatal(err)
		}
		part, err := writer.CreateFormFile("archive", "backup.tar")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(archive); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		request("POST", "/api/local/host/restore", writer.FormDataContentType(), &upload, want, ui.URL)
	}
	target := hostSettings{
		ConnectionID: connectionID("Browse"),
		Database:     database.Config{Type: database.SQLite, Address: filepath.Join(dir, "restored.sqlite")},
	}
	restore(target, 422)
	target.ConnectionID = connectionID("Restore")
	restore(target, 204)
	restore(target, 422)
	restored := startHost(target)
	if err := requestBackup(restored.LocalURL, backupToken); !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("expected the restored server to require its own token, got %v", err)
	}
	_, token, err = managed.Login(ctx, restored.LocalURL, email, password)
	if err != nil {
		t.Fatalf("restored account could not sign in: %v", err)
	}
	remote, err = managed.NewClient(restored.LocalURL, "team", token)
	if err != nil {
		t.Fatal(err)
	}
	if err := remote.CheckAccess(ctx); err != nil {
		t.Fatalf("restored drive access failed: %v", err)
	}
	file, err := remote.Stat(ctx, "test.txt")
	if err != nil {
		t.Fatal(err)
	}
	data := make([]byte, len(contents))
	n, err := remote.ReadRange(ctx, file, 0, data)
	if err != nil || n != len(contents) || string(data) != contents {
		t.Fatalf("restored file mismatch: %q (%d bytes, %v)", data, n, err)
	}

	host.mu.Lock()
	host.cancel()
	host.mu.Unlock()
	host.wait()
	restartCtx, stopRestart := context.WithCancel(ctx)
	restarted := &localHost{ctx: restartCtx, dir: dir}
	defer func() { stopRestart(); restarted.wait() }()
	restarted.resume()
	restarted.mu.Lock()
	restartedStatus := restarted.status
	restarted.mu.Unlock()
	if restartedStatus.State != "running" {
		t.Fatalf("sharing did not resume with the saved configuration: %+v", restartedStatus)
	}
	if _, _, err := managed.Login(ctx, restartedStatus.LocalURL, email, password); err != nil {
		t.Fatalf("the resumed host did not use the saved database: %v", err)
	}
}

func eventually(t *testing.T, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !check() {
		if time.Now().After(deadline) {
			t.Fatal("condition did not become true")
		}
		time.Sleep(50 * time.Millisecond)
	}
}
