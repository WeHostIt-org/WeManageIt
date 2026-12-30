// Package objectstore reads and writes objects in Amazon S3 and
// S3-compatible stores (Cloudflare R2, MinIO), Azure Blob Storage and
// Google Cloud Storage behind one interface, without vendor SDKs: S3 is
// signed with Signature Version 4, Azure with Shared Key, and Google with
// a service account's OAuth token.
package objectstore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Object is an object's key and metadata.
type Object struct {
	Key         string    `json:"key"`
	Size        int64     `json:"size"`
	ContentType string    `json:"contentType"`
	Modified    time.Time `json:"modified"`
}

// Store is a bucket or container.
type Store interface {
	Put(ctx context.Context, key string, body io.Reader, size int64, contentType string) error
	Get(ctx context.Context, key string) (io.ReadCloser, Object, error)
	// Range reads part of an object: length bytes from offset on, or fewer
	// at its end.
	Range(ctx context.Context, key string, offset, length int64) (io.ReadCloser, error)
	// Stat reads an object's metadata.
	Stat(ctx context.Context, key string) (Object, error)
	Delete(ctx context.Context, key string) error
	// List returns up to limit objects under prefix in key order, starting
	// after the page token an earlier call returned; next is empty on the
	// last page.
	List(ctx context.Context, prefix, page string, limit int) (objects []Object, next string, err error)
}

// ErrNotFound is a missing object.
var ErrNotFound = errors.New("The object does not exist")

func byteRange(offset, length int64) string {
	return fmt.Sprintf("bytes=%d-%d", offset, offset+length-1)
}

// partial is the body of a ranged read. A server that ignores the range
// sends the whole object; what was not asked for is skipped.
func partial(res *http.Response, offset, length int64) (io.ReadCloser, error) {
	if res.StatusCode != http.StatusPartialContent {
		if _, err := io.CopyN(io.Discard, res.Body, offset); err != nil {
			res.Body.Close()
			return nil, err
		}
	}
	return struct {
		io.Reader
		io.Closer
	}{io.LimitReader(res.Body, length), res.Body}, nil
}
