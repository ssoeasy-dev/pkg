package s3

import (
	"context"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/ssoeasy-dev/pkg/errors"
)

// Presign generates a pre-signed URL for the given object, valid for the specified duration.
func (c *Client) Presign(ctx context.Context, key string, ttl time.Duration) (string, error) {
	if key == "" {
		return "", errors.New(errors.ErrInvalidArgument, "key cannot be empty")
	}
	if ttl <= 0 {
		return "", errors.New(errors.ErrInvalidArgument, "TTL must be positive")
	}

	out, err := c.presignClient.PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(c.bucket),
		Key:    aws.String(key),
	}, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", errors.NewWrapf(errors.ErrInternal, err, "failed to presign %q", key)
	}
	return out.URL, nil
}

// PresignPut generates a pre-signed URL for uploading an object via HTTP PUT,
// valid for the specified duration.
//
// Optional contentType is passed to s3.PutObjectInput, but the current
// aws-sdk-go-v2 presign implementation removes the Content-Type header when
// ContentLength is unset, so it is not included in X-Amz-SignedHeaders and is
// not bound by the signature. The uploader sends Content-Type itself and the
// actual type must be validated on the server after the upload.
func (c *Client) PresignPut(ctx context.Context, key string, contentType *string, ttl time.Duration) (string, error) {
	if key == "" {
		return "", errors.New(errors.ErrInvalidArgument, "key cannot be empty")
	}
	if ttl <= 0 {
		return "", errors.New(errors.ErrInvalidArgument, "TTL must be positive")
	}
	if contentType != nil && *contentType == "" {
		return "", errors.New(errors.ErrInvalidArgument, "content type cannot be empty")
	}

	out, err := c.presignClient.PresignPutObject(ctx, &s3.PutObjectInput{
		Bucket:      aws.String(c.bucket),
		Key:         aws.String(key),
		ContentType: contentType,
	}, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", errors.NewWrapf(errors.ErrInternal, err, "failed to presign PUT %q", key)
	}
	return out.URL, nil
}
