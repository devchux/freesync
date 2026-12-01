package storage

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"golang.org/x/sync/errgroup"
)

const multipartThreshold = 64 << 20
const maxMultipartParts = 10000

func remainingSize(body io.ReadSeeker) (int64, error) {
	start, err := body.Seek(0, io.SeekCurrent)
	if err != nil {
		return 0, err
	}
	end, err := body.Seek(0, io.SeekEnd)
	if err != nil {
		return 0, err
	}
	_, err = body.Seek(start, io.SeekStart)
	return end - start, err
}

func (s *S3) multipartSession(ctx context.Context, in *s3.CreateMultipartUploadInput) (*string, map[int32]types.Part, bool, error) {
	checkpoint, durable := ctx.Value(uploadCheckpointKey{}).(uploadCheckpoint)
	uploadID := aws.String(checkpoint.id)
	confirmed := make(map[int32]types.Part)
	if checkpoint.id != "" {
		pages := s3.NewListPartsPaginator(s.client, &s3.ListPartsInput{
			Bucket: &s.bucket, Key: in.Key, UploadId: uploadID,
		})
		for pages.HasMorePages() {
			page, err := pages.NextPage(ctx)
			if err != nil {
				var missing *types.NoSuchUpload
				if !errors.As(err, &missing) {
					return nil, nil, durable, fmt.Errorf("list confirmed S3 parts: %w", err)
				}
				uploadID = aws.String("")
				clear(confirmed)
				break
			}
			for _, part := range page.Parts {
				confirmed[aws.ToInt32(part.PartNumber)] = part
			}
		}
	}
	if *uploadID == "" {
		upload, err := s.client.CreateMultipartUpload(ctx, in)
		if err != nil {
			return nil, nil, durable, fmt.Errorf("start S3 multipart upload: %w", err)
		}
		uploadID = upload.UploadId
		if aws.ToString(uploadID) == "" {
			return nil, nil, durable, errors.New("S3 returned an empty multipart upload ID")
		}
		if durable {
			if err := checkpoint.save(*uploadID); err != nil {
				return nil, nil, durable, err
			}
		}
	}

	return uploadID, confirmed, durable, nil
}

func (s *S3) putMultipart(ctx context.Context, in *s3.PutObjectInput, body io.ReadSeeker, size int64) (result error) {
	partSize := max(int64(multipartThreshold), 1+(size-1)/maxMultipartParts)
	if partSize > 5<<30 {
		return ErrUploadTooLarge
	}
	start, err := body.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	source, ok := body.(io.ReaderAt)
	if !ok {
		source = &seekingReaderAt{ReadSeeker: body}
	}
	uploadID, confirmed, durable, err := s.multipartSession(ctx, &s3.CreateMultipartUploadInput{
		Bucket: &s.bucket, Key: in.Key, Metadata: in.Metadata,
		ChecksumAlgorithm: types.ChecksumAlgorithmSha256,
	})
	if err != nil {
		return err
	}
	defer func() {
		if result == nil || durable {
			return
		}
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		_, err := s.client.AbortMultipartUpload(cleanup, &s3.AbortMultipartUploadInput{
			Bucket: &s.bucket, Key: in.Key, UploadId: uploadID,
		})
		// Completion might have succeeded despite a lost response. Preserve the
		// original error for the queue's commit-ID check and retry handling.
		if err != nil {
			var missing *types.NoSuchUpload
			if !errors.As(err, &missing) {
				result = errors.Join(result, fmt.Errorf("abort S3 multipart upload: %w", err))
			}
		}
	}()
	parts := make([]types.CompletedPart, 1+(size-1)/partSize)
	group, uploadCtx := errgroup.WithContext(ctx)
	group.SetLimit(4)
	for index := range parts {
		if uploadCtx.Err() != nil {
			break
		}
		group.Go(func() error {
			if err := uploadCtx.Err(); err != nil {
				return err
			}
			offset := int64(index) * partSize
			length := min(partSize, size-offset)
			reader := io.NewSectionReader(source, start+offset, length)
			part, err := uploadPart(uploadCtx, s, in.Key, uploadID, reader, length, int32(index+1), confirmed[int32(index+1)])
			parts[index] = part
			return err
		})
	}
	if err := group.Wait(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if _, err := body.Seek(start+size, io.SeekStart); err != nil {
		return err
	}
	_, err = s.client.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{
		Bucket: &s.bucket, Key: in.Key, UploadId: uploadID,
		IfMatch: in.IfMatch, IfNoneMatch: in.IfNoneMatch,
		MultipartUpload: &types.CompletedMultipartUpload{Parts: parts},
	})
	if err != nil {
		return fmt.Errorf("complete S3 multipart upload: %w", err)
	}
	return nil
}

func uploadPart(ctx context.Context, s *S3, key, uploadID *string, reader *io.SectionReader, length int64, number int32, confirmed types.Part) (types.CompletedPart, error) {
	hash := sha256.New()
	if n, err := io.Copy(hash, reader); err != nil || n != length {
		return types.CompletedPart{}, fmt.Errorf("read S3 upload part %d: %w", number, errors.Join(io.ErrUnexpectedEOF, err))
	}
	checksum := base64.StdEncoding.EncodeToString(hash.Sum(nil))
	if aws.ToInt64(confirmed.Size) == length && aws.ToString(confirmed.ChecksumSHA256) == checksum && aws.ToString(confirmed.ETag) != "" {
		return types.CompletedPart{PartNumber: &number, ETag: confirmed.ETag, ChecksumSHA256: &checksum}, nil
	}
	if _, err := reader.Seek(0, io.SeekStart); err != nil {
		return types.CompletedPart{}, err
	}
	out, err := s.client.UploadPart(ctx, &s3.UploadPartInput{
		Bucket: &s.bucket, Key: key, UploadId: uploadID,
		Body: reader, ChecksumSHA256: &checksum, ContentLength: aws.Int64(length), PartNumber: &number,
		ChecksumAlgorithm: types.ChecksumAlgorithmSha256,
	})
	if err != nil {
		return types.CompletedPart{}, fmt.Errorf("upload S3 part %d: %w", number, err)
	}
	if aws.ToString(out.ChecksumSHA256) != checksum || aws.ToString(out.ETag) == "" {
		return types.CompletedPart{}, fmt.Errorf("S3 returned an invalid checksum or ETag for part %d", number)
	}
	return types.CompletedPart{PartNumber: &number, ETag: out.ETag, ChecksumSHA256: &checksum}, nil
}

type seekingReaderAt struct {
	io.ReadSeeker
	mu sync.Mutex
}

func (r *seekingReaderAt) ReadAt(p []byte, offset int64) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, err := r.Seek(offset, io.SeekStart); err != nil {
		return 0, err
	}
	return io.ReadFull(r, p)
}

// copyMultipart transfers byte ranges within S3 and applies the destination
// condition when publishing the completed object.
func (s *S3) copyMultipart(ctx context.Context, in *s3.CopyObjectInput, size int64) (result error) {
	partSize := max(int64(256<<20), 1+(size-1)/maxMultipartParts)
	if partSize > 5<<30 {
		return ErrUploadTooLarge
	}
	upload, err := s.client.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{
		Bucket: in.Bucket, Key: in.Key, Metadata: in.Metadata,
		CacheControl: in.CacheControl, ContentDisposition: in.ContentDisposition, ContentEncoding: in.ContentEncoding,
		ContentLanguage: in.ContentLanguage, ContentType: in.ContentType, Expires: in.Expires,
		WebsiteRedirectLocation: in.WebsiteRedirectLocation,
	})
	if err != nil {
		return err
	}
	defer func() {
		if result == nil {
			return
		}
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		_, err := s.client.AbortMultipartUpload(cleanup, &s3.AbortMultipartUploadInput{
			Bucket: in.Bucket, Key: in.Key, UploadId: upload.UploadId,
		})
		var missing *types.NoSuchUpload
		if err != nil && !errors.As(err, &missing) {
			result = errors.Join(result, err)
		}
	}()
	parts := make([]types.CompletedPart, 0, 1+(size-1)/partSize)
	for offset := int64(0); offset < size; offset += partSize {
		number := int32(len(parts) + 1)
		byteRange := fmt.Sprintf("bytes=%d-%d", offset, min(offset+partSize, size)-1)
		out, err := s.client.UploadPartCopy(ctx, &s3.UploadPartCopyInput{
			Bucket: in.Bucket, Key: in.Key, UploadId: upload.UploadId, PartNumber: &number,
			CopySource: in.CopySource, CopySourceIfMatch: in.CopySourceIfMatch, CopySourceRange: &byteRange,
		})
		if err != nil {
			return err
		}
		if out.CopyPartResult == nil || out.CopyPartResult.ETag == nil {
			return errors.New("S3 multipart copy returned a part without an ETag")
		}
		part := out.CopyPartResult
		parts = append(parts, types.CompletedPart{PartNumber: &number, ETag: part.ETag,
			ChecksumCRC32: part.ChecksumCRC32, ChecksumCRC32C: part.ChecksumCRC32C,
			ChecksumCRC64NVME: part.ChecksumCRC64NVME, ChecksumSHA1: part.ChecksumSHA1, ChecksumSHA256: part.ChecksumSHA256})
	}
	_, err = s.client.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{
		Bucket: in.Bucket, Key: in.Key, UploadId: upload.UploadId,
		IfMatch: in.IfMatch, IfNoneMatch: in.IfNoneMatch, MultipartUpload: &types.CompletedMultipartUpload{Parts: parts},
	})
	return err
}
