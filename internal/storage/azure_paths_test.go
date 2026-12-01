package storage

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
)

type pathTestCredential struct{}

func (pathTestCredential) GetToken(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error) {
	return azcore.AccessToken{Token: "test", ExpiresOn: time.Now().Add(time.Hour)}, nil
}

func TestAzurePathRenameSendsConditionsAndFollowsContinuation(t *testing.T) {
	var requests int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.Method != http.MethodPut || r.URL.Path != "/container/new folder" ||
			r.Header.Get("x-ms-rename-source") != "/container/old%20folder" || r.Header.Get("Authorization") != "Bearer test" {
			t.Errorf("unexpected rename request: %s %s", r.Method, r.URL)
		}
		if requests == 1 {
			if r.Header.Get("x-ms-source-if-match") != `"source"` || r.Header.Get("If-None-Match") != "*" {
				t.Error("initial rename was unconditional")
			}
			w.Header().Set("x-ms-continuation", "next page")
		} else if r.URL.Query().Get("continuation") != "next page" {
			t.Error("follow-up request omitted the continuation")
		}
		w.WriteHeader(http.StatusCreated)
	}))
	defer server.Close()
	endpoint, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	store := AzureBlob{container: "container", credential: pathTestCredential{}}
	if err := store.renamePath(t.Context(), endpoint, "old folder", `"source"`, "new folder", ""); err != nil {
		t.Fatal(err)
	}
	if requests != 2 {
		t.Fatalf("got %d rename requests", requests)
	}
}
