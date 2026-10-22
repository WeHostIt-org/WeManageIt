// Package objectstore reads and writes objects in Amazon S3 and
// S3-compatible stores (Cloudflare R2, MinIO), Azure Blob Storage and
// Google Cloud Storage behind one interface, without vendor SDKs: S3 is
// signed with Signature Version 4, Azure with Shared Key, and Google with
// a service account's OAuth token.
package objectstore

import (
	"context"
	"errors"
	"io"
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
	Delete(ctx context.Context, key string) error
	// List returns up to limit objects under prefix in key order, starting
	// after the page token an earlier call returned; next is empty on the
	// last page.
	List(ctx context.Context, prefix, page string, limit int) (objects []Object, next string, err error)
}

// ErrNotFound is a missing object.
var ErrNotFound = errors.New("The object does not exist")
