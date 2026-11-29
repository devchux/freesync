package storage

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
)

func TestS3CustomEndpoint(t *testing.T) {
	t.Setenv("AWS_ACCESS_KEY_ID", "test-key")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test-secret")
	t.Setenv("AWS_SESSION_TOKEN", "")
	t.Setenv("AWS_REGION", "default-region")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/bucket" || r.URL.Query().Get("list-type") != "2" {
			t.Errorf("unexpected list URL %s", r.URL)
		}
		if auth := r.Header.Get("Authorization"); !strings.Contains(auth, "Credential=connection-key/") || !strings.Contains(auth, "/custom-region/s3/") {
			t.Errorf("request did not use configured signing region: %s", auth)
		}
		w.Header().Set("Content-Type", "application/xml")
		_, _ = w.Write([]byte("<ListBucketResult><IsTruncated>false</IsTruncated></ListBucketResult>"))
	}))
	defer server.Close()

	store, err := NewS3(t.Context(), "bucket", server.URL+"/", "custom-region", aws.Credentials{
		AccessKeyID: "connection-key", SecretAccessKey: "connection-secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.List(t.Context(), ""); err != nil {
		t.Fatal(err)
	}
}
