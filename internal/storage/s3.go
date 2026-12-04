package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
)

// S3 stores objects in an existing bucket.
type S3 struct {
	client          *s3.Client
	bucket          string
	nativeAWS       bool
	conditionalCopy bool
}

// NewS3 uses the AWS SDK credential chain and accepts a per-connection endpoint and region.
func NewS3(ctx context.Context, bucket, endpoint, region string, keys aws.Credentials) (*S3, error) {
	if strings.TrimSpace(bucket) == "" {
		return nil, errors.New("S3 bucket is required")
	}
	endpoint = strings.TrimRight(strings.TrimSpace(endpoint), "/")
	if endpoint != "" {
		u, err := url.Parse(endpoint)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") ||
			u.Hostname() == "" || u.User != nil || u.ForceQuery || u.RawQuery != "" || strings.Contains(endpoint, "#") {
			return nil, errors.New("S3 endpoint must be an HTTP or HTTPS URL without credentials, a query, or a fragment")
		}
	}
	cfg := aws.Config{Region: strings.TrimSpace(region)}
	if keys.HasKeys() {
		cfg.Credentials = aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
			return keys, nil
		})
	} else {
		if keys.AccessKeyID != "" || keys.SecretAccessKey != "" || keys.SessionToken != "" {
			return nil, errors.New("both an S3 access key ID and secret access key are required")
		}
		var err error
		cfg, err = config.LoadDefaultConfig(ctx, config.WithRegion(cfg.Region))
		if err != nil {
			return nil, fmt.Errorf("load AWS configuration: %w", err)
		}
	}
	if cfg.Region == "" {
		return nil, errors.New("S3 region is required")
	}
	client := s3.NewFromConfig(cfg, func(options *s3.Options) {
		if endpoint != "" {
			options.BaseEndpoint = aws.String(endpoint)
			options.UsePathStyle = true
			options.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
			options.ResponseChecksumValidation = aws.ResponseChecksumValidationWhenRequired
		}
	})
	return &S3{client: client, bucket: bucket, nativeAWS: endpoint == "" && client.Options().BaseEndpoint == nil}, nil
}

// Put uploads an object using a seekable body so the SDK can retry the request.
func (s *S3) Put(ctx context.Context, key string, body io.ReadSeeker) error {
	return s.put(ctx, &s3.PutObjectInput{Key: &key, Body: body})
}

// PutIfUnchanged creates an object for an empty revision or replaces the matching revision.
func (s *S3) PutIfUnchanged(ctx context.Context, key, revision, commitID string, body io.ReadSeeker) error {
	in := &s3.PutObjectInput{Key: &key, Body: body}
	if commitID != "" {
		in.Metadata = map[string]string{commitMetadata: commitID}
		if strings.HasPrefix(commitID, SymlinkPrefix) {
			in.Metadata[symlinkMetadata] = "1"
		}
	}
	if revision == "" {
		in.IfNoneMatch = aws.String("*")
	} else {
		in.IfMatch = &revision
	}
	size, err := remainingSize(body)
	if err != nil {
		return err
	}
	if size >= multipartThreshold {
		err = s.putMultipart(ctx, in, body, size)
	} else {
		err = s.put(ctx, in)
	}
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.ErrorCode() {
		case "PreconditionFailed":
			return errors.Join(ErrFileChanged, err)
		case "EntityTooLarge":
			return errors.Join(ErrUploadTooLarge, err)
		case "NoSuchKey", "NotFound":
			if revision != "" {
				return errors.Join(ErrFileChanged, err)
			}
		}
	}
	return err
}

func (s *S3) put(ctx context.Context, in *s3.PutObjectInput) error {
	in.Bucket = &s.bucket
	if s.nativeAWS {
		in.ChecksumAlgorithm = types.ChecksumAlgorithmSha256
	}
	if _, err := s.client.PutObject(ctx, in); err != nil {
		return fmt.Errorf("put S3 object %q: %w", aws.ToString(in.Key), err)
	}
	return nil
}

// MoveFile uses the atomic rename API on AWS S3 Express directory buckets.
func (s *S3) MoveFile(ctx context.Context, source FileInfo, destination, revision string) error {
	if !s.nativeAWS || !strings.HasSuffix(s.bucket, "--x-s3") {
		return ErrNativeMoveUnsupported
	}
	in := &s3.RenameObjectInput{
		Bucket: &s.bucket, Key: &destination, RenameSource: aws.String((&url.URL{Path: "/" + source.Key}).EscapedPath()),
		SourceIfMatch: &source.Revision,
	}
	if revision == "" {
		in.DestinationIfNoneMatch = aws.String("*")
	} else {
		in.DestinationIfMatch = &revision
	}
	_, err := s.client.RenameObject(ctx, in)
	return copyConflict(err)
}

// CanCopyMove reports support for a conditional single-request copy.
// EnableConditionalCopy enables server-side moves for a verified S3-compatible
// endpoint. It must enforce source copy, destination write and delete conditions.
func (s *S3) EnableConditionalCopy() { s.conditionalCopy = true }

func (s *S3) CanCopyMove(size int64) bool {
	return (s.nativeAWS || s.conditionalCopy) && size >= 0 && size <= 50_000_000_000_000
}

// CopyMove copies the observed source to a conditional destination and marks
// the result so the queue can recognize it after an interrupted response.
func (s *S3) CopyMove(ctx context.Context, source, sourceRevision, destination, revision, id string) error {
	if !s.CanCopyMove(0) {
		return ErrNativeMoveUnsupported
	}
	head, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: &s.bucket, Key: &source, IfMatch: &sourceRevision})
	if err != nil {
		return copyConflict(err)
	}
	if !s.CanCopyMove(aws.ToInt64(head.ContentLength)) {
		return ErrNativeMoveUnsupported
	}
	metadata := head.Metadata
	if metadata == nil {
		metadata = make(map[string]string)
	}
	metadata[commitMetadata] = id
	in := &s3.CopyObjectInput{
		Bucket: &s.bucket, Key: &destination, CopySource: aws.String((&url.URL{Path: s.bucket + "/" + source}).EscapedPath()),
		CopySourceIfMatch: &sourceRevision, Metadata: metadata, MetadataDirective: types.MetadataDirectiveReplace,
		CacheControl: head.CacheControl, ContentDisposition: head.ContentDisposition, ContentEncoding: head.ContentEncoding,
		ContentLanguage: head.ContentLanguage, ContentType: head.ContentType, Expires: head.Expires,
		WebsiteRedirectLocation: head.WebsiteRedirectLocation,
	}
	if revision == "" {
		in.IfNoneMatch = aws.String("*")
	} else {
		in.IfMatch = &revision
	}
	if size := aws.ToInt64(head.ContentLength); size > 5_000_000_000 {
		err = s.copyMultipart(ctx, in, size)
	} else {
		_, err = s.client.CopyObject(ctx, in)
	}
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) && apiErr.ErrorCode() == "NotImplemented" {
		return ErrNativeMoveUnsupported
	}
	return copyConflict(err)
}

func copyConflict(err error) error {
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.ErrorCode() {
		case "PreconditionFailed", "NoSuchKey", "NotFound", "ConditionalRequestConflict":
			return errors.Join(ErrFileChanged, err)
		}
	}
	return err
}

// Get streams an object. The caller must close the returned body.
func (s *S3) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	out, err := s.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		return nil, fmt.Errorf("get S3 object %q: %w", key, err)
	}
	return out.Body, nil
}

// List returns all objects whose keys start with prefix.
func (s *S3) List(ctx context.Context, prefix string) ([]Object, error) {
	return s.list(ctx, prefix, nil)
}

// ListDirectory returns objects and common prefixes immediately below prefix.
func (s *S3) ListDirectory(ctx context.Context, prefix string) ([]Object, error) {
	return s.list(ctx, prefix, aws.String("/"))
}

// DirectoryInfo uses a marker when one exists. For an implicit directory,
// the first stored descendant provides an approximate modification time.
func (s *S3) DirectoryInfo(ctx context.Context, prefix string) (FileInfo, error) {
	page, err := s.client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{
		Bucket:  aws.String(s.bucket),
		Prefix:  aws.String(prefix),
		MaxKeys: aws.Int32(1),
	})
	if err != nil {
		return FileInfo{}, err
	}
	if len(page.Contents) == 0 {
		return FileInfo{}, nil
	}
	object := page.Contents[0]
	return FileInfo{Object: Object{Key: aws.ToString(object.Key), LastModified: aws.ToTime(object.LastModified)}}, nil
}

func (s *S3) list(ctx context.Context, prefix string, delimiter *string) ([]Object, error) {
	pages := s3.NewListObjectsV2Paginator(s.client, &s3.ListObjectsV2Input{
		Bucket:    aws.String(s.bucket),
		Prefix:    aws.String(prefix),
		Delimiter: delimiter,
	})
	objects := make([]Object, 0)
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, fmt.Errorf("list S3 objects with prefix %q: %w", prefix, err)
		}
		for _, child := range page.CommonPrefixes {
			objects = append(objects, Object{Key: aws.ToString(child.Prefix)})
		}
		for _, object := range page.Contents {
			objects = append(objects, Object{
				Key:            aws.ToString(object.Key),
				ListedRevision: aws.ToString(object.ETag),
				Size:           aws.ToInt64(object.Size),
				LastModified:   aws.ToTime(object.LastModified),
			})
		}
	}
	return objects, nil
}

// Delete removes the object at key.
func (s *S3) Delete(ctx context.Context, key string) error {
	return s.delete(ctx, key, nil)
}

// DeleteObjects deletes a batch of up to 1,000 objects.
func (s *S3) DeleteObjects(ctx context.Context, objects []Object) error {
	keys := make([]types.ObjectIdentifier, 0, len(objects))
	for _, object := range objects {
		keys = append(keys, types.ObjectIdentifier{Key: aws.String(object.Key)})
	}
	result, err := s.client.DeleteObjects(ctx, &s3.DeleteObjectsInput{
		Bucket: &s.bucket,
		Delete: &types.Delete{Objects: keys, Quiet: aws.Bool(true)},
	})
	if err != nil {
		return err
	}
	if len(result.Errors) != 0 {
		first := result.Errors[0]
		return fmt.Errorf("delete %q: %s: %s", aws.ToString(first.Key), aws.ToString(first.Code), aws.ToString(first.Message))
	}
	return nil
}

func (s *S3) DeleteIfUnchanged(ctx context.Context, key, revision string) error {
	return s.delete(ctx, key, &revision)
}

func (s *S3) delete(ctx context.Context, key string, revision *string) error {
	_, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &s.bucket, Key: &key, IfMatch: revision})
	var apiErr smithy.APIError
	if revision != nil && errors.As(err, &apiErr) {
		switch apiErr.ErrorCode() {
		case "NoSuchKey", "NotFound":
			return nil
		case "PreconditionFailed":
			return errors.Join(ErrFileChanged, err)
		}
	}
	if err != nil {
		return fmt.Errorf("delete S3 object %q: %w", key, err)
	}
	return nil
}
