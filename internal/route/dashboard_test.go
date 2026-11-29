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
		for _, path := range []string{"/setup", "/connections", "/settings", "/login", "/signup", "/api/unknown"} {
			t.Run(string(mode)+path, func(t *testing.T) {
				response := httptest.NewRecorder()
				handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
				want := http.StatusNotFound
				if (mode == DirectStorage && (path == "/setup" || path == "/connections" || path == "/settings")) ||
					(mode == ManagedDrives && (path == "/login" || path == "/signup")) {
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
