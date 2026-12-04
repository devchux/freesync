package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"io"

	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/blob"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/bloberror"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/blockblob"
)

// Put blocks under IDs derived from the immutable commit and the block bytes.
// A confirmed block can be reused after an interrupted response or remount.
func (a *AzureBlob) putResumable(ctx context.Context, key, id string, body io.ReadSeeker, opts *azblob.UploadStreamOptions) error {
	size, err := remainingSize(body)
	if err != nil {
		return err
	}
	if size < 8<<20 {
		return a.put(ctx, key, body, opts)
	}
	blockSize := max(int64(8<<20), 1+(size-1)/maxAzurePatchBlocks)
	if blockSize > 100<<20 {
		return ErrUploadTooLarge
	}
	target := a.client.ServiceClient().NewContainerClient(a.container).NewBlockBlobClient(key)
	confirmed, err := azureUncommittedBlocks(ctx, target)
	if err != nil {
		return err
	}
	blocks := make([]string, 0, 1+(size-1)/blockSize)
	data := make([]byte, blockSize)
	for remaining := size; remaining > 0; {
		length := min(blockSize, remaining)
		part := data[:length]
		if _, err := io.ReadFull(body, part); err != nil {
			return err
		}
		blockID := azureWriteBlockID(id, len(blocks), part)
		if confirmed[blockID] != length {
			_, err := target.StageBlock(ctx, blockID, readSeekCloser{bytes.NewReader(part)}, &blockblob.StageBlockOptions{
				TransactionalValidation: blob.TransferValidationTypeComputeCRC64(),
			})
			if err != nil {
				return err
			}
		}
		blocks = append(blocks, blockID)
		remaining -= length
	}
	_, err = target.CommitBlockList(ctx, blocks, &blockblob.CommitBlockListOptions{
		AccessConditions: opts.AccessConditions, Metadata: opts.Metadata,
	})
	return err
}

func azureWriteBlockID(id string, index int, data []byte) string {
	commitHash := sha256.Sum256([]byte(id))
	partHash := sha256.Sum256(data)
	var rawID [64]byte
	copy(rawID[:28], commitHash[:28])
	binary.BigEndian.PutUint32(rawID[28:32], uint32(index))
	copy(rawID[32:], partHash[:])
	return base64.StdEncoding.EncodeToString(rawID[:])
}

func azureUncommittedBlocks(ctx context.Context, target *blockblob.Client) (map[string]int64, error) {
	out, err := target.GetBlockList(ctx, blockblob.BlockListTypeUncommitted, nil)
	if err != nil && !bloberror.HasCode(err, bloberror.BlobNotFound) {
		return nil, err
	}
	confirmed := make(map[string]int64, len(out.UncommittedBlocks))
	for _, block := range out.UncommittedBlocks {
		if block != nil && block.Name != nil && block.Size != nil {
			confirmed[*block.Name] = *block.Size
		}
	}
	return confirmed, nil
}

type readSeekCloser struct{ io.ReadSeeker }

func (readSeekCloser) Close() error { return nil }
