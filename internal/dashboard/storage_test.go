package dashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDashboardS3ConnectionTest(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Query().Get("list-type") != "2" {
			t.Errorf("unexpected provider request %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		_, _ = w.Write([]byte("<ListBucketResult><IsTruncated>false</IsTruncated></ListBucketResult>"))
	}))
	defer provider.Close()
	t.Setenv("AWS_REGION", "us-east-1")
	t.Setenv("AWS_ACCESS_KEY_ID", "test-key")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test-secret")
	t.Setenv("AWS_ENDPOINT_URL_S3", provider.URL)

	dashboard := dashboardStorage{ctx: context.Background()}
	for _, tc := range []struct {
		name, origin string
		status       int
	}{
		{"foreign origin", "https://example.com", http.StatusForbidden},
		{"loopback origin", "http://127.0.0.1:8385", http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8385/api/direct/connections/test",
				strings.NewReader(`{"settings":{"provider":"s3","s3":{"bucket":"test-bucket"}}}`))
			req.Header.Set("Origin", tc.origin)
			req.Header.Set("Content-Type", "application/json")
			response := httptest.NewRecorder()
			dashboard.test(response, req)
			if response.Code != tc.status {
				t.Fatalf("got status %d, want %d", response.Code, tc.status)
			}
			if tc.status == http.StatusOK && strings.TrimSpace(response.Body.String()) != `{"writable":true}` {
				t.Fatalf("unexpected capability response %s", response.Body.String())
			}
		})
	}
}
