package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/blob"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/blockblob"
	"github.com/devchux/freesync/internal/chunks"
)

const maxAzurePatchBlocks = 50_000

func (a *AzureBlob) PatchSupported() bool { return a.CanCopyMove(0) }

func (a *AzureBlob) CanPatchSize(size int64) bool {
	return a.PatchSupported() && size >= 0 && size <= maxAzurePatchBlocks*maxRebuiltPatchPart
}

func (a *AzureBlob) PutPatch(ctx context.Context, key, revision, id string, patch chunks.Patch) error {
	if !a.PatchSupported() {
		return ErrNativeMoveUnsupported
	}
	file, err := patchBase(ctx, a, key, revision, patch)
	if err != nil {
		return err
	}
	if patch.Size == 0 {
		return a.PutIfUnchanged(ctx, key, revision, id, bytes.NewReader(nil))
	}
	if !a.CanPatchSize(patch.Size) {
		return ErrUploadTooLarge
	}
	partSize := max(int64(8<<20), 1+(patch.Size-1)/maxAzurePatchBlocks)
	target := a.client.ServiceClient().NewContainerClient(a.container).NewBlockBlobClient(key)
	tag := azcore.ETag(revision)
	access := &blob.AccessConditions{ModifiedAccessConditions: &blob.ModifiedAccessConditions{IfMatch: &tag}}
	head, err := target.GetProperties(ctx, &blob.GetPropertiesOptions{AccessConditions: access})
	if err != nil {
		return azureCopyConflict(err)
	}
	metadata := head.Metadata
	if metadata == nil {
		metadata = make(map[string]*string)
	}
	metadata[commitMetadata] = &id
	var confirmed map[string]int64
	if _, durable := ctx.Value(uploadCheckpointKey{}).(uploadCheckpoint); durable {
		confirmed, err = azureUncommittedBlocks(ctx, target)
		if err != nil {
			return azureCopyConflict(err)
		}
	}
	blocks := make([]string, 0, 1+(patch.Size-1)/partSize)
	var token azcore.AccessToken
	for start := int64(0); start < patch.Size; {
		end := start + min(partSize, patch.Size-start)
		data, err := readPatchPart(ctx, a, file, patch, start, end, true)
		if err != nil {
			return err
		}
		block := patchBlockID(id, len(blocks))
		if data != nil {
			block = azureWriteBlockID(id, len(blocks), data)
		}
		if confirmed[block] == end-start {
			blocks = append(blocks, block)
			start = end
			continue
		}
		if data == nil {
			if time.Until(token.ExpiresOn) < time.Minute {
				token, err = a.credential.GetToken(ctx, policy.TokenRequestOptions{Scopes: []string{"https://storage.azure.com/.default"}})
				if err != nil {
					return err
				}
			}
			authorization := "Bearer " + token.Token
			_, err = target.StageBlockFromURL(ctx, block, target.URL(), &blockblob.StageBlockFromURLOptions{
				CopySourceAuthorization:        &authorization,
				SourceModifiedAccessConditions: &blob.SourceModifiedAccessConditions{SourceIfMatch: &tag},
				Range:                          blob.HTTPRange{Offset: start, Count: end - start},
			})
		} else {
			_, err = target.StageBlock(ctx, block, readSeekCloser{bytes.NewReader(data)}, &blockblob.StageBlockOptions{TransactionalValidation: blob.TransferValidationTypeComputeCRC64()})
		}
		if err != nil {
			return azureCopyConflict(err)
		}
		blocks = append(blocks, block)
		start = end
	}
	_, err = target.CommitBlockList(ctx, blocks, &blockblob.CommitBlockListOptions{
		Metadata: metadata, AccessConditions: access,
		HTTPHeaders: azureBlobHeaders(head),
	})
	return azureCopyConflict(err)
}

func patchBlockID(id string, index int) string {
	hash := sha256.Sum256([]byte(id))
	// Match the block ID length used by the Azure SDK's UploadStream.
	value := make([]byte, 64)
	copy(value, hash[:])
	binary.BigEndian.PutUint32(value[32:], uint32(index))
	return base64.StdEncoding.EncodeToString(value)
}
