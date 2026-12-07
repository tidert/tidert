package objstore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
)

// S3 is one bucket of any S3-compatible store: Cloudflare R2, MinIO, Ceph, SeaweedFS, Amazon S3.
type S3 struct {
	bucket  string
	client  *s3.Client
	presign *s3.PresignClient
}

func NewS3(c Config, bucket string) (*S3, error) {
	endpoint := c.Endpoint
	if endpoint == "" {
		if c.AccountID == "" {
			return nil, errors.New("objstore: an endpoint (or an R2 account id) is needed")
		}
		endpoint = "https://" + c.AccountID + ".r2.cloudflarestorage.com"
	}
	region := c.Region
	if region == "" {
		region = "auto"
	}
	client := s3.New(s3.Options{
		Region:       region,
		BaseEndpoint: aws.String(endpoint),
		Credentials:  credentials.NewStaticCredentialsProvider(c.AccessKeyID, c.SecretAccessKey, ""),
		// Path-style addresses (endpoint/bucket/key): what every self-hosted store answers.
		UsePathStyle: true,
		HTTPClient:   &http.Client{Timeout: 2 * time.Minute},
		// Only the checksums every S3-compatible store takes.
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
		ResponseChecksumValidation: aws.ResponseChecksumValidationWhenRequired,
	})
	return &S3{bucket: bucket, client: client, presign: s3.NewPresignClient(client)}, nil
}

// NewR2 is NewS3, kept for the callers of before.
func NewR2(c Config, bucket string) (*S3, error) { return NewS3(c, bucket) }

func (r *S3) Remote() bool { return true }

func notFound(err error) bool {
	var api smithy.APIError
	if errors.As(err, &api) {
		switch api.ErrorCode() {
		case "NoSuchKey", "NotFound", "404":
			return true
		}
	}
	return false
}

func (r *S3) Put(ctx context.Context, key string, body io.Reader, size int64, contentType, cacheControl string) error {
	if !ValidKey(key) {
		return fmt.Errorf("objstore: invalid key %q", key)
	}
	in := &s3.PutObjectInput{Bucket: aws.String(r.bucket), Key: aws.String(key), Body: body}
	if size >= 0 {
		in.ContentLength = aws.Int64(size)
	}
	if contentType != "" {
		in.ContentType = aws.String(contentType)
	}
	if cacheControl != "" {
		in.CacheControl = aws.String(cacheControl)
	}
	_, err := r.client.PutObject(ctx, in)
	return err
}

func (r *S3) Head(ctx context.Context, key string) (Info, error) {
	out, err := r.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String(r.bucket), Key: aws.String(key)})
	if err != nil {
		if notFound(err) {
			return Info{}, ErrNotFound
		}
		return Info{}, err
	}
	return Info{Size: aws.ToInt64(out.ContentLength), ContentType: aws.ToString(out.ContentType), CacheControl: aws.ToString(out.CacheControl)}, nil
}

func (r *S3) Get(ctx context.Context, key string) (io.ReadCloser, Info, error) {
	out, err := r.client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(r.bucket), Key: aws.String(key)})
	if err != nil {
		if notFound(err) {
			return nil, Info{}, ErrNotFound
		}
		return nil, Info{}, err
	}
	return out.Body, Info{Size: aws.ToInt64(out.ContentLength), ContentType: aws.ToString(out.ContentType), CacheControl: aws.ToString(out.CacheControl)}, nil
}

func (r *S3) Delete(ctx context.Context, key string) error {
	_, err := r.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: aws.String(r.bucket), Key: aws.String(key)})
	if err != nil && notFound(err) {
		return nil
	}
	return err
}

func (r *S3) List(ctx context.Context, prefix string, fn func(key string, size int64) error) error {
	p := s3.NewListObjectsV2Paginator(r.client, &s3.ListObjectsV2Input{Bucket: aws.String(r.bucket), Prefix: aws.String(prefix)})
	for p.HasMorePages() {
		page, err := p.NextPage(ctx)
		if err != nil {
			return err
		}
		for _, o := range page.Contents {
			if err := fn(aws.ToString(o.Key), aws.ToInt64(o.Size)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *S3) PresignPut(ctx context.Context, key, contentType string, size int64, ttl time.Duration) (string, map[string]string, error) {
	if !ValidKey(key) {
		return "", nil, fmt.Errorf("objstore: invalid key %q", key)
	}
	in := &s3.PutObjectInput{Bucket: aws.String(r.bucket), Key: aws.String(key), ContentType: aws.String(contentType)}
	if size > 0 {
		in.ContentLength = aws.Int64(size)
	}
	req, err := r.presign.PresignPutObject(ctx, in, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", nil, err
	}
	return req.URL, map[string]string{"Content-Type": contentType}, nil
}

func (r *S3) PresignGet(ctx context.Context, key string, ttl time.Duration, as GetAs) (string, error) {
	in := &s3.GetObjectInput{Bucket: aws.String(r.bucket), Key: aws.String(key)}
	if as.ContentType != "" {
		in.ResponseContentType = aws.String(as.ContentType)
	}
	if as.ContentDisposition != "" {
		in.ResponseContentDisposition = aws.String(as.ContentDisposition)
	}
	req, err := r.presign.PresignGetObject(ctx, in, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", err
	}
	return req.URL, nil
}
