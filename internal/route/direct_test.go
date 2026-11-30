package route

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDirectRoutes(t *testing.T) {
	respond := func(name string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(name))
		}
	}
	handler := Direct(respond("provider"), respond("connections"), respond("save"), respond("test"), respond("mount"), respond("status"), respond("browse"), respond("preview"), respond("upload"), respond("folder"), respond("delete"), respond("transfer"), respond("serve"))
	for _, tc := range []struct {
		method, path, want string
	}{
		{"GET", "/api/direct/provider", "provider"},
		{"GET", "/api/direct/connections", "connections"},
		{"POST", "/api/direct/connections", "save"},
		{"POST", "/api/direct/connections/test", "test"},
		{"POST", "/api/direct/mount", "mount"},
		{"GET", "/api/direct/mount", "status"},
		{"POST", "/api/direct/browse", "browse"},
		{"POST", "/api/direct/files", "upload"},
		{"POST", "/api/direct/folders", "folder"},
		{"DELETE", "/api/direct/files", "delete"},
		{"POST", "/api/direct/files/transfer", "transfer"},
		{"GET", "/api/direct/files/transfer/example", "serve"},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, httptest.NewRequest(tc.method, tc.path, nil))
			if response.Code != http.StatusOK || response.Body.String() != tc.want {
				t.Fatalf("got %d %q, want 200 %q", response.Code, response.Body.String(), tc.want)
			}
		})
	}
}
