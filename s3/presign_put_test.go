package s3

import (
	"context"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/ssoeasy-dev/pkg/errors"
)

func newTestClient(t *testing.T) *Client {
	t.Helper()
	client, err := NewClient(&Config{
		Endpoint:       "http://localhost:9000",
		Region:         "us-east-1",
		AccessKey:      "test-access-key",
		SecretKey:      "test-secret-key",
		Bucket:         "test-bucket",
		ForcePathStyle: true,
	})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	return client
}

func TestClient_PresignPut_InvalidArgs(t *testing.T) {
	c := &Client{}
	ctx := context.Background()
	empty := ""

	tests := []struct {
		name        string
		key         string
		contentType *string
		ttl         time.Duration
	}{
		{"empty key", "", nil, time.Hour},
		{"zero ttl", "key", nil, 0},
		{"negative ttl", "key", nil, -time.Minute},
		{"empty content type", "key", &empty, time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := c.PresignPut(ctx, tt.key, tt.contentType, tt.ttl)
			if !errors.Is(err, errors.ErrInvalidArgument) {
				t.Fatalf("expected ErrInvalidArgument, got %v", err)
			}
		})
	}
}

func TestClient_PresignPut_URL(t *testing.T) {
	c := newTestClient(t)
	ctx := context.Background()
	key := "photos/order-1/photo.jpg"
	contentType := "image/jpeg"

	t.Run("with content type", func(t *testing.T) {
		rawURL, err := c.PresignPut(ctx, key, &contentType, 10*time.Minute)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		u, err := url.Parse(rawURL)
		if err != nil {
			t.Fatalf("parse url: %v", err)
		}
		if u.Path != "/test-bucket/"+key {
			t.Errorf("path = %q, want %q", u.Path, "/test-bucket/"+key)
		}

		q := u.Query()
		if got := q.Get("X-Amz-Expires"); got != "600" {
			t.Errorf("X-Amz-Expires = %q, want %q", got, "600")
		}
		if q.Get("X-Amz-Signature") == "" {
			t.Error("X-Amz-Signature is empty")
		}
		if q.Get("X-Amz-Algorithm") == "" {
			t.Error("X-Amz-Algorithm is empty")
		}
		if q.Get("X-Amz-Credential") == "" {
			t.Error("X-Amz-Credential is empty")
		}
		signedHeaders, err := url.QueryUnescape(q.Get("X-Amz-SignedHeaders"))
		if err != nil {
			t.Fatalf("unescape signed headers: %v", err)
		}
		// NOTE: aws-sdk-go-v2 removes the Content-Type header from presigned
		// PutObject requests when ContentLength is unset (see
		// aws/transport/http.RemoveContentTypeHeader), so only "host" ends up
		// in X-Amz-SignedHeaders in the current SDK version.
		if !strings.Contains(signedHeaders, "host") {
			t.Errorf("X-Amz-SignedHeaders = %q, want it to contain %q", signedHeaders, "host")
		}
	})

	t.Run("without content type", func(t *testing.T) {
		rawURL, err := c.PresignPut(ctx, key, nil, 5*time.Minute)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		u, err := url.Parse(rawURL)
		if err != nil {
			t.Fatalf("parse url: %v", err)
		}
		q := u.Query()
		if got := q.Get("X-Amz-Expires"); got != "300" {
			t.Errorf("X-Amz-Expires = %q, want %q", got, "300")
		}
		if q.Get("X-Amz-Signature") == "" {
			t.Error("X-Amz-Signature is empty")
		}
		signedHeaders, err := url.QueryUnescape(q.Get("X-Amz-SignedHeaders"))
		if err != nil {
			t.Fatalf("unescape signed headers: %v", err)
		}
		if strings.Contains(signedHeaders, "content-type") {
			t.Errorf("X-Amz-SignedHeaders = %q, should not contain content-type", signedHeaders)
		}
	})
}
