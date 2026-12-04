package storage

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/bloberror"
)

var azurePathClient = http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}}

func (a *AzureBlob) dataLakeEndpoint(ctx context.Context) (*url.URL, error) {
	service := a.client.ServiceClient()
	endpoint, err := url.Parse(service.URL())
	if err != nil {
		return nil, err
	}
	account, ok := strings.CutSuffix(endpoint.Host, ".blob.core.windows.net")
	if !ok || account == "" || strings.Contains(account, ".") || a.credential == nil {
		return nil, ErrNativeMoveUnsupported
	}
	switch a.namespace.Load() {
	case -1:
		return nil, ErrNativeMoveUnsupported
	case 0:
		info, err := service.GetAccountInfo(ctx, nil)
		if err != nil {
			if bloberror.HasCode(err, bloberror.AuthorizationPermissionMismatch, bloberror.AuthorizationFailure) {
				return nil, ErrNativeMoveUnsupported
			}
			return nil, err
		}
		if info.IsHierarchicalNamespaceEnabled == nil || !*info.IsHierarchicalNamespaceEnabled {
			a.namespace.Store(-1)
			return nil, ErrNativeMoveUnsupported
		}
		a.namespace.Store(1)
	}
	return &url.URL{Scheme: "https", Host: account + ".dfs.core.windows.net"}, nil
}

func (a *AzureBlob) MoveFile(ctx context.Context, source FileInfo, destination, revision string) error {
	endpoint, err := a.dataLakeEndpoint(ctx)
	if err != nil {
		return err
	}
	return a.renamePath(ctx, endpoint, source.Key, source.Revision, destination, revision)
}

func (a *AzureBlob) RenameDirectory(ctx context.Context, source, destination string) error {
	return a.renameDirectory(ctx, source, destination, true)
}

func (a *AzureBlob) RenameDirectoryNoReplace(ctx context.Context, source, destination string) error {
	return a.renameDirectory(ctx, source, destination, false)
}

func (a *AzureBlob) renameDirectory(ctx context.Context, source, destination string, replaceEmpty bool) error {
	endpoint, err := a.dataLakeEndpoint(ctx)
	if err != nil {
		return err
	}
	info, err := a.Stat(ctx, source)
	if err != nil {
		return err
	}
	revision, err := a.directoryRenameRevision(ctx, endpoint, destination)
	if err != nil {
		return err
	}
	if revision != "" {
		if !replaceEmpty {
			return fs.ErrExist
		}
		children, err := a.ListDirectory(ctx, destination+"/")
		if err != nil {
			return err
		}
		for _, child := range children {
			if child.Key != destination+"/" || child.Size != 0 {
				return ErrDirectoryNotEmpty
			}
		}
	}
	return a.renamePath(ctx, endpoint, source, info.Revision, destination, revision)
}

func (a *AzureBlob) directoryRenameRevision(ctx context.Context, endpoint *url.URL, key string) (string, error) {
	target := *endpoint
	target.Path = "/" + a.container + "/" + key
	req, err := a.pathRequest(ctx, http.MethodHead, &target)
	if err != nil {
		return "", err
	}
	response, err := azurePathClient.Do(req)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusNotFound:
		return "", nil
	case http.StatusForbidden:
		return "", fs.ErrPermission
	case http.StatusOK:
		if response.Header.Get("x-ms-resource-type") != "directory" {
			return "", fs.ErrExist
		}
		revision := response.Header.Get("ETag")
		if revision == "" || revision == "*" {
			return "", ErrFileChanged
		}
		return revision, nil
	default:
		return "", fmt.Errorf("Azure Data Lake path properties returned HTTP %d (%s)", response.StatusCode, response.Header.Get("x-ms-error-code"))
	}
}

func (a *AzureBlob) pathRequest(ctx context.Context, method string, endpoint *url.URL) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, endpoint.String(), nil)
	if err != nil {
		return nil, err
	}
	token, err := a.credential.GetToken(ctx, policy.TokenRequestOptions{Scopes: []string{"https://storage.azure.com/.default"}})
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token.Token)
	req.Header.Set("x-ms-version", "2023-11-03")
	req.Header.Set("x-ms-date", time.Now().UTC().Format(http.TimeFormat))
	return req, nil
}

func (a *AzureBlob) renamePath(ctx context.Context, endpoint *url.URL, source, sourceRevision, destination, revision string) error {
	if sourceRevision == "" || sourceRevision == "*" || revision == "*" {
		return ErrFileChanged
	}
	endpoint.Path = "/" + a.container + "/" + destination
	renameSource := (&url.URL{Path: "/" + a.container + "/" + source}).EscapedPath()
	params := url.Values{"mode": {"posix"}}
	for {
		endpoint.RawQuery = params.Encode()
		req, err := a.pathRequest(ctx, http.MethodPut, endpoint)
		if err != nil {
			return err
		}
		req.Header.Set("x-ms-rename-source", renameSource)
		if params.Get("continuation") == "" {
			req.Header.Set("x-ms-source-if-match", sourceRevision)
			if revision == "" {
				req.Header.Set("If-None-Match", "*")
			} else {
				req.Header.Set("If-Match", revision)
			}
		}
		response, err := azurePathClient.Do(req)
		if err != nil {
			return err
		}
		response.Body.Close()
		switch response.StatusCode {
		case http.StatusCreated, http.StatusOK:
			continuation := response.Header.Get("x-ms-continuation")
			if continuation == "" {
				return nil
			}
			if continuation == params.Get("continuation") {
				return errors.New("Azure rename returned the same continuation token twice")
			}
			params.Set("continuation", continuation)
		case http.StatusNotFound, http.StatusPreconditionFailed, http.StatusConflict:
			if response.Header.Get("x-ms-error-code") == "DirectoryNotEmpty" {
				return ErrDirectoryNotEmpty
			}
			return ErrFileChanged
		case http.StatusForbidden:
			return fs.ErrPermission
		default:
			return fmt.Errorf("Azure Data Lake rename returned HTTP %d (%s)", response.StatusCode, response.Header.Get("x-ms-error-code"))
		}
	}
}
