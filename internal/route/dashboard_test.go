//go:build dashboard

package route

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDirectDashboardPageRoutes(t *testing.T) {
	for _, mode := range []Mode{DirectStorage, ManagedDrives} {
		handler := Dashboard(mode, http.NotFoundHandler())
		for _, path := range []string{"/welcome", "/server", "/setup", "/connections", "/connections/new", "/connections/example/files", "/shared", "/files", "/activity", "/trash", "/settings", "/settings/sharing", "/settings/restore-backup", "/settings/open-server", "/settings/mount-drive", "/host", "/mount", "/scanner", "/login", "/signup", "/authorize", "/invite/team", "/api/unknown"} {
			t.Run(string(mode)+path, func(t *testing.T) {
				response := httptest.NewRecorder()
				handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
				want := http.StatusNotFound
				if path == "/files" || path == "/activity" || path == "/trash" || path == "/settings" || (mode == DirectStorage && (path == "/welcome" || path == "/server" || path == "/setup" || path == "/connections" || path == "/connections/new" || path == "/connections/example/files" || path == "/settings/sharing" || path == "/settings/restore-backup" || path == "/settings/open-server" || path == "/settings/mount-drive" || path == "/host")) ||
					(mode == ManagedDrives && (path == "/login" || path == "/signup" || path == "/authorize" || path == "/invite/team")) {
					want = http.StatusOK
				}
				if response.Code != want {
					t.Fatalf("status %d, want %d", response.Code, want)
				}
				if want == http.StatusOK && !strings.Contains(response.Body.String(), `id="root"`) {
					t.Fatal("response did not contain the dashboard entry point")
				}
			})
		}
	}
}
