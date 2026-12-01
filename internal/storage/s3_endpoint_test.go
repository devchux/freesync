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

func TestCompatibleEndpointMultipartMoveConditions(t *testing.T) {
	var parts int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/xml")
		switch {
		case r.Method == http.MethodHead && r.URL.Path == "/bucket/old":
			if r.Header.Get("If-Match") != `"source"` {
				t.Error("source HEAD was unconditional")
			}
			w.Header().Set("Content-Length", "6000000000")
		case r.Method == http.MethodPost && r.URL.Query().Has("uploads"):
			if r.Header.Get("x-amz-meta-freesync_commit") != "move-id" {
				t.Error("multipart destination has no replay marker")
			}
			_, _ = w.Write([]byte("<InitiateMultipartUploadResult><UploadId>test-upload</UploadId></InitiateMultipartUploadResult>"))
		case r.Method == http.MethodPut && r.URL.Query().Has("partNumber"):
			parts++
			if r.Header.Get("x-amz-copy-source-if-match") != `"source"` ||
				r.Header.Get("x-amz-copy-source-range") == "" || r.Header.Get("x-amz-copy-source") != "bucket/old" {
				t.Error("part copy is missing source conditions or range")
			}
			_, _ = w.Write([]byte("<CopyPartResult><ETag>part</ETag></CopyPartResult>"))
		case r.Method == http.MethodPost && r.URL.Query().Get("uploadId") == "test-upload":
			if r.Header.Get("If-None-Match") != "*" {
				t.Error("multipart completion was unconditional")
			}
			_, _ = w.Write([]byte("<CompleteMultipartUploadResult><ETag>new</ETag></CompleteMultipartUploadResult>"))
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()

	store, err := NewS3(t.Context(), "bucket", server.URL, "custom-region",
		aws.Credentials{AccessKeyID: "test", SecretAccessKey: "test"})
	if err != nil {
		t.Fatal(err)
	}
	if store.CanCopyMove(6_000_000_000) {
		t.Fatal("custom endpoint enabled server-side moves without opt-in")
	}
	store.EnableConditionalCopy()
	if err := store.CopyMove(t.Context(), "old", `"source"`, "new", "", "move-id"); err != nil {
		t.Fatal(err)
	}
	if parts <= 1 {
		t.Fatalf("copied only %d parts", parts)
	}
}

func TestS3DirectoryListingFollowsContinuationWithDelimiter(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		if query.Get("prefix") != "docs/" || query.Get("delimiter") != "/" {
			t.Errorf("unexpected directory query %s", query.Encode())
		}
		w.Header().Set("Content-Type", "application/xml")
		switch query.Get("continuation-token") {
		case "":
			_, _ = w.Write([]byte("<ListBucketResult><IsTruncated>true</IsTruncated><NextContinuationToken>next</NextContinuationToken><CommonPrefixes><Prefix>docs/sub/</Prefix></CommonPrefixes></ListBucketResult>"))
		case "next":
			_, _ = w.Write([]byte("<ListBucketResult><IsTruncated>false</IsTruncated><Contents><Key>docs/file</Key><Size>42</Size></Contents></ListBucketResult>"))
		default:
			t.Errorf("unexpected continuation query %s", query.Encode())
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer server.Close()
	store, err := NewS3(t.Context(), "bucket", server.URL, "custom-region",
		aws.Credentials{AccessKeyID: "test", SecretAccessKey: "test"})
	if err != nil {
		t.Fatal(err)
	}
	objects, err := store.ListDirectory(t.Context(), "docs/")
	if err != nil {
		t.Fatal(err)
	}
	if len(objects) != 2 || objects[0].Key != "docs/sub/" || objects[1].Key != "docs/file" || objects[1].Size != 42 {
		t.Fatalf("directory objects = %#v", objects)
	}
}
