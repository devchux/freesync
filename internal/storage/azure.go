package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/blob"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/bloberror"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/blockblob"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/container"
)

// AzureBlob stores block blobs in an existing container.
type AzureBlob struct {
	client     *azblob.Client
	container  string
	credential azcore.TokenCredential
	namespace  atomic.Int32
}

// NewAzureBlob uses the default Azure credential chain for the account's HTTPS service URL.
func NewAzureBlob(serviceURL, container string) (*AzureBlob, error) {
	if strings.TrimSpace(container) == "" {
		return nil, errors.New("Azure Blob container is required")
	}
	endpoint, err := url.Parse(serviceURL)
	if err != nil || endpoint.Scheme != "https" || endpoint.Hostname() == "" || endpoint.User != nil || endpoint.RawQuery != "" || endpoint.Fragment != "" {
		return nil, errors.New("Azure Blob service URL must be an HTTPS endpoint without credentials, query parameters, or a fragment")
	}

	credential, err := azidentity.NewDefaultAzureCredential(nil)
	if err != nil {
		return nil, fmt.Errorf("load Azure credentials: %w", err)
	}
	client, err := azblob.NewClient(serviceURL, credential, nil)
	if err != nil {
		return nil, fmt.Errorf("create Azure Blob client: %w", err)
	}
	return &AzureBlob{client: client, container: container, credential: credential}, nil
}

// Put uploads a block blob, replacing an existing blob at the same key.
func (a *AzureBlob) Put(ctx context.Context, key string, body io.ReadSeeker) error {
	return a.put(ctx, key, body, nil)
}

// PutIfUnchanged creates a blob for an empty revision or replaces the matching revision.
func (a *AzureBlob) PutIfUnchanged(ctx context.Context, key, revision, commitID string, body io.ReadSeeker) error {
	conditions := &blob.ModifiedAccessConditions{}
	if revision == "" {
		anyRevision := azcore.ETag("*")
		conditions.IfNoneMatch = &anyRevision
	} else {
		expected := azcore.ETag(revision)
		conditions.IfMatch = &expected
	}
	opts := &azblob.UploadStreamOptions{
		AccessConditions: &blob.AccessConditions{ModifiedAccessConditions: conditions},
	}
	if commitID != "" {
		opts.Metadata = map[string]*string{commitMetadata: &commitID}
		if strings.HasPrefix(commitID, SymlinkPrefix) {
			marker := "1"
			opts.Metadata[symlinkMetadata] = &marker
		}
	}
	var err error
	if _, durable := ctx.Value(uploadCheckpointKey{}).(uploadCheckpoint); durable && commitID != "" {
		err = a.putResumable(ctx, key, commitID, body, opts)
	} else {
		err = a.put(ctx, key, body, opts)
	}
	if bloberror.HasCode(err, bloberror.ConditionNotMet, bloberror.BlobAlreadyExists) ||
		(revision != "" && bloberror.HasCode(err, bloberror.BlobNotFound)) {
		return errors.Join(ErrFileChanged, err)
	}
	if bloberror.HasCode(err, bloberror.BlockCountExceedsLimit, bloberror.RequestBodyTooLarge) {
		return errors.Join(ErrUploadTooLarge, err)
	}
	return err
}

func (a *AzureBlob) CanCopyMove(size int64) bool {
	return a.credential != nil && size >= 0 && size <= 50_000*(100<<20)
}

func (a *AzureBlob) CopyMove(ctx context.Context, source, sourceRevision, destination, revision, id string) error {
	if a.credential == nil {
		return ErrNativeMoveUnsupported
	}
	container := a.client.ServiceClient().NewContainerClient(a.container)
	from := container.NewBlobClient(source)
	expected := azcore.ETag(sourceRevision)
	head, err := from.GetProperties(ctx, &blob.GetPropertiesOptions{
		AccessConditions: &blob.AccessConditions{ModifiedAccessConditions: &blob.ModifiedAccessConditions{IfMatch: &expected}},
	})
	if err != nil {
		return azureCopyConflict(err)
	}
	if head.ContentLength == nil || !a.CanCopyMove(*head.ContentLength) || len(from.URL()) > 2048 {
		return ErrNativeMoveUnsupported
	}
	token, err := a.credential.GetToken(ctx, policy.TokenRequestOptions{Scopes: []string{"https://storage.azure.com/.default"}})
	if err != nil {
		return err
	}
	authorization := "Bearer " + token.Token
	metadata := head.Metadata
	if metadata == nil {
		metadata = make(map[string]*string)
	}
	for key := range metadata {
		if strings.EqualFold(key, commitMetadata) {
			delete(metadata, key)
		}
	}
	metadata[commitMetadata] = &id
	condition := &blob.ModifiedAccessConditions{}
	if revision == "" {
		any := azcore.ETag("*")
		condition.IfNoneMatch = &any
	} else {
		target := azcore.ETag(revision)
		condition.IfMatch = &target
	}
	target := container.NewBlockBlobClient(destination)
	access := &blob.AccessConditions{ModifiedAccessConditions: condition}
	sourceCondition := &blob.SourceModifiedAccessConditions{SourceIfMatch: &expected}
	if *head.ContentLength <= 5000<<20 {
		_, err = target.UploadBlobFromURL(ctx, from.URL(), &blockblob.UploadBlobFromURLOptions{
			Metadata: metadata, CopySourceAuthorization: &authorization,
			AccessConditions: access, SourceModifiedAccessConditions: sourceCondition,
		})
		return azureCopyConflict(err)
	}

	size := *head.ContentLength
	const blockSize = int64(100 << 20)
	blocks := make([]string, 0, 1+(size-1)/blockSize)
	for offset := int64(0); offset < size; offset += blockSize {
		if time.Until(token.ExpiresOn) < time.Minute {
			token, err = a.credential.GetToken(ctx, policy.TokenRequestOptions{Scopes: []string{"https://storage.azure.com/.default"}})
			if err != nil {
				return err
			}
			authorization = "Bearer " + token.Token
		}
		block := patchBlockID(id, len(blocks))
		_, err := target.StageBlockFromURL(ctx, block, from.URL(), &blockblob.StageBlockFromURLOptions{
			CopySourceAuthorization: &authorization, SourceModifiedAccessConditions: sourceCondition,
			Range: blob.HTTPRange{Offset: offset, Count: min(blockSize, size-offset)},
		})
		if err != nil {
			return azureCopyConflict(err)
		}
		blocks = append(blocks, block)
	}
	_, err = target.CommitBlockList(ctx, blocks, &blockblob.CommitBlockListOptions{
		Metadata: metadata, AccessConditions: access,
		HTTPHeaders: azureBlobHeaders(head),
	})
	return azureCopyConflict(err)
}

func azureBlobHeaders(head blob.GetPropertiesResponse) *blob.HTTPHeaders {
	return &blob.HTTPHeaders{
		BlobCacheControl: head.CacheControl, BlobContentDisposition: head.ContentDisposition,
		BlobContentEncoding: head.ContentEncoding, BlobContentLanguage: head.ContentLanguage,
		BlobContentType: head.ContentType, BlobContentMD5: head.ContentMD5,
	}
}

func azureCopyConflict(err error) error {
	var response *azcore.ResponseError
	if bloberror.HasCode(err, bloberror.BlobAlreadyExists, bloberror.BlobNotFound) ||
		errors.As(err, &response) && response.StatusCode == 412 {
		return errors.Join(ErrFileChanged, err)
	}
	return err
}

func (a *AzureBlob) put(ctx context.Context, key string, body io.ReadSeeker, opts *azblob.UploadStreamOptions) error {
	if opts == nil {
		opts = &azblob.UploadStreamOptions{}
	}
	opts.TransactionalValidation = blob.TransferValidationTypeComputeCRC64()
	if _, err := a.client.UploadStream(ctx, a.container, key, body, opts); err != nil {
		return fmt.Errorf("put Azure blob %q: %w", key, err)
	}
	return nil
}

// Get streams a blob. The caller must close the returned body.
func (a *AzureBlob) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	out, err := a.client.DownloadStream(ctx, a.container, key, nil)
	if err != nil {
		return nil, fmt.Errorf("get Azure blob %q: %w", key, err)
	}
	return out.NewRetryReader(ctx, nil), nil
}

// List returns all blobs whose keys start with prefix.
func (a *AzureBlob) List(ctx context.Context, prefix string) ([]Object, error) {
	pages := a.client.NewListBlobsFlatPager(a.container, &azblob.ListBlobsFlatOptions{Prefix: &prefix})
	objects := make([]Object, 0)
	for pages.More() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, fmt.Errorf("list Azure blobs with prefix %q: %w", prefix, err)
		}
		if page.Segment == nil {
			continue
		}
		objects, err = appendAzureObjects(objects, page.Segment.BlobItems)
		if err != nil {
			return nil, err
		}
	}
	return objects, nil
}

// ListDirectory returns blobs and virtual directories immediately below prefix.
func (a *AzureBlob) ListDirectory(ctx context.Context, prefix string) ([]Object, error) {
	client := a.client.ServiceClient().NewContainerClient(a.container)
	pages := client.NewListBlobsHierarchyPager("/", &container.ListBlobsHierarchyOptions{Prefix: &prefix})
	var objects []Object
	for pages.More() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, fmt.Errorf("list Azure directory with prefix %q: %w", prefix, err)
		}
		if page.Segment == nil {
			continue
		}
		for _, child := range page.Segment.BlobPrefixes {
			if child == nil || child.Name == nil {
				return nil, errors.New("Azure Blob listing returned a prefix without a name")
			}
			objects = append(objects, Object{Key: *child.Name})
		}
		objects, err = appendAzureObjects(objects, page.Segment.BlobItems)
		if err != nil {
			return nil, err
		}
	}
	return objects, nil
}

func appendAzureObjects(objects []Object, blobs []*container.BlobItem) ([]Object, error) {
	for _, blob := range blobs {
		if blob == nil || blob.Name == nil {
			return nil, errors.New("Azure Blob listing returned a blob without a name")
		}
		object := Object{Key: *blob.Name}
		if blob.Properties != nil {
			if blob.Properties.ETag != nil {
				object.ListedRevision = string(*blob.Properties.ETag)
			}
			if blob.Properties.ResourceType != nil && *blob.Properties.ResourceType == "directory" {
				object.Key = strings.TrimSuffix(object.Key, "/") + "/"
			}
			if blob.Properties.ContentLength != nil {
				object.Size = *blob.Properties.ContentLength
			}
			object.Created = blob.Properties.CreationTime
			if blob.Properties.LastModified != nil {
				object.LastModified = *blob.Properties.LastModified
			}
		}
		objects = append(objects, object)
	}
	return objects, nil
}

// Delete removes the blob at key.
func (a *AzureBlob) Delete(ctx context.Context, key string) error {
	return a.delete(ctx, key, nil)
}

func (a *AzureBlob) DeleteIfUnchanged(ctx context.Context, key, revision string) error {
	tag := azcore.ETag(revision)
	return a.delete(ctx, key, &azblob.DeleteBlobOptions{
		AccessConditions: &blob.AccessConditions{ModifiedAccessConditions: &blob.ModifiedAccessConditions{IfMatch: &tag}},
	})
}

func (a *AzureBlob) delete(ctx context.Context, key string, opts *azblob.DeleteBlobOptions) error {
	_, err := a.client.DeleteBlob(ctx, a.container, key, opts)
	if bloberror.HasCode(err, bloberror.BlobNotFound) {
		return nil
	}
	if opts != nil && bloberror.HasCode(err, bloberror.ConditionNotMet) {
		return errors.Join(ErrFileChanged, err)
	}
	if err != nil {
		return fmt.Errorf("delete Azure blob %q: %w", key, err)
	}
	return nil
}
