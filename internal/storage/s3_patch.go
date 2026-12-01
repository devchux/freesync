package storage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/devchux/freesync/internal/chunks"
)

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
