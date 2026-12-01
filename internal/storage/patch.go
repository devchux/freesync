package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"sort"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/blob"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/blockblob"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/devchux/freesync/internal/chunks"
)

func patchBase(ctx context.Context, reader Reader, key, revision string, patch chunks.Patch) (FileInfo, error) {
	file, err := reader.Stat(ctx, key)
	if errors.Is(err, fs.ErrNotExist) || err == nil && file.Revision != revision {
		return FileInfo{}, ErrFileChanged
	}
	if err != nil {
		return FileInfo{}, err
	}
	if revision == "" || patch.Size < 0 || patch.Preserved < 0 || patch.Preserved > min(file.Size, patch.Size) ||
		chunks.ValidateEdits(patch.Size, patch.Edits) != nil {
		return FileInfo{}, fs.ErrInvalid
	}
	return file, nil
}

func readPatchPart(ctx context.Context, reader Reader, file FileInfo, patch chunks.Patch, start, end int64, copyAllowed bool) ([]byte, error) {
	index := sort.Search(len(patch.Edits), func(i int) bool {
		edit := patch.Edits[i]
		return edit.Offset+int64(len(edit.Data)) > start
	})
	if copyAllowed && end <= patch.Preserved && (index == len(patch.Edits) || patch.Edits[index].Offset >= end) {
		return nil, nil // Copy the entire range on the provider.
	}
	data := make([]byte, end-start)
	readGap := func(from, to int64) error {
		to = min(to, patch.Preserved)
		if to <= from {
			return nil
		}
		part := data[from-start : to-start]
		n, err := reader.ReadRange(ctx, file, from, part)
		if err == nil && n != len(part) {
			err = io.ErrUnexpectedEOF
		}
		return err
	}
	cursor := start
	for _, edit := range patch.Edits[index:] {
		if edit.Offset >= end {
			break
		}
		from, to := max(start, edit.Offset), min(end, edit.Offset+int64(len(edit.Data)))
		if err := readGap(cursor, from); err != nil {
			return nil, err
		}
		copy(data[from-start:to-start], edit.Data[from-edit.Offset:to-edit.Offset])
		cursor = to
	}
	return data, readGap(cursor, end)
}

const maxRebuiltPatchPart = 32 << 20

func (s *S3) PatchSupported() bool { return s.CanCopyMove(0) }

func (s *S3) CanPatchSize(size int64) bool {
	return s.PatchSupported() && size >= 0 && size <= maxMultipartParts*maxRebuiltPatchPart
}

func (s *S3) PutPatch(ctx context.Context, key, revision, id string, patch chunks.Patch) (result error) {
	if !s.PatchSupported() {
		return ErrNativeMoveUnsupported
	}
	file, err := patchBase(ctx, s, key, revision, patch)
	if err != nil {
		return err
	}
	if patch.Size == 0 {
		return s.PutIfUnchanged(ctx, key, revision, id, bytes.NewReader(nil))
	}
	// UploadPartCopy only accepts a byte range from source objects larger than 5 MiB.
	if file.Size <= 5<<20 && patch.Size <= multipartThreshold {
		data, err := readPatchPart(ctx, s, file, patch, 0, patch.Size, false)
		if err != nil {
			return err
		}
		return s.PutIfUnchanged(ctx, key, revision, id, bytes.NewReader(data))
	}
	if !s.CanPatchSize(patch.Size) {
		return ErrUploadTooLarge
	}
	head, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: &s.bucket, Key: &key, IfMatch: &revision})
	if err != nil {
		return copyConflict(err)
	}
	metadata := head.Metadata
	if metadata == nil {
		metadata = make(map[string]string)
	}
	metadata[commitMetadata] = id
	uploadID, confirmed, durable, err := s.multipartSession(ctx, &s3.CreateMultipartUploadInput{
		Bucket: &s.bucket, Key: &key, Metadata: metadata,
		CacheControl: head.CacheControl, ContentDisposition: head.ContentDisposition, ContentEncoding: head.ContentEncoding,
		ContentLanguage: head.ContentLanguage, ContentType: head.ContentType, Expires: head.Expires,
		WebsiteRedirectLocation: head.WebsiteRedirectLocation, ChecksumAlgorithm: types.ChecksumAlgorithmSha256,
	})
	if err != nil {
		return err
	}
	defer func() {
		if result != nil && !durable {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			defer cancel()
			_, _ = s.client.AbortMultipartUpload(cleanup, &s3.AbortMultipartUploadInput{Bucket: &s.bucket, Key: &key, UploadId: uploadID})
		}
	}()
	partSize := max(int64(8<<20), 1+(patch.Size-1)/maxMultipartParts)
	source := (&url.URL{Path: s.bucket + "/" + key}).EscapedPath()
	parts := make([]types.CompletedPart, 0, 1+(patch.Size-1)/partSize)
	for start := int64(0); start < patch.Size; {
		end := start + min(partSize, patch.Size-start)
		data, err := readPatchPart(ctx, s, file, patch, start, end, file.Size > 5<<20)
		if err != nil {
			return err
		}
		number := int32(len(parts) + 1)
		var part types.CompletedPart
		if existing := confirmed[number]; data == nil && aws.ToInt64(existing.Size) == end-start &&
			aws.ToString(existing.ETag) != "" && aws.ToString(existing.ChecksumSHA256) != "" {
			part = types.CompletedPart{PartNumber: &number, ETag: existing.ETag, ChecksumSHA256: existing.ChecksumSHA256}
		} else if data == nil {
			rangeHeader := fmt.Sprintf("bytes=%d-%d", start, end-1)
			out, err := s.client.UploadPartCopy(ctx, &s3.UploadPartCopyInput{
				Bucket: &s.bucket, Key: &key, UploadId: uploadID, PartNumber: &number,
				CopySource: &source, CopySourceIfMatch: &revision, CopySourceRange: &rangeHeader,
			})
			if err != nil {
				return copyConflict(err)
			}
			if out.CopyPartResult == nil || out.CopyPartResult.ETag == nil {
				return errors.New("S3 patch copy returned no ETag")
			}
			part = types.CompletedPart{PartNumber: &number, ETag: out.CopyPartResult.ETag, ChecksumSHA256: out.CopyPartResult.ChecksumSHA256}
		} else {
			part, err = uploadPart(ctx, s, &key, uploadID, io.NewSectionReader(bytes.NewReader(data), 0, int64(len(data))), int64(len(data)), number, confirmed[number])
			if err != nil {
				return copyConflict(err)
			}
		}
		parts = append(parts, part)
		start = end
	}
	_, err = s.client.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{
		Bucket: &s.bucket, Key: &key, UploadId: uploadID, IfMatch: &revision,
		MultipartUpload: &types.CompletedMultipartUpload{Parts: parts},
	})
	return copyConflict(err)
}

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

type readSeekCloser struct{ io.ReadSeeker }

func (readSeekCloser) Close() error { return nil }

func patchBlockID(id string, index int) string {
	hash := sha256.Sum256([]byte(id))
	// Match the block ID length used by the Azure SDK's UploadStream.
	value := make([]byte, 64)
	copy(value, hash[:])
	binary.BigEndian.PutUint32(value[32:], uint32(index))
	return base64.StdEncoding.EncodeToString(value)
}
