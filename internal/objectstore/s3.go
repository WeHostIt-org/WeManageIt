package objectstore

import (
	"context"
	"io"

	"wemanageit/internal/s3"
)

// S3 is a bucket in Amazon S3 or an S3-compatible store.
type S3 struct{ Client *s3.Client }

func (s S3) Put(ctx context.Context, key string, body io.Reader, size int64, contentType string) error {
	return s.Client.Put(ctx, key, body, size, contentType)
}

func (s S3) Get(ctx context.Context, key string) (io.ReadCloser, Object, error) {
	body, o, err := s.Client.Open(ctx, key)
	if s3.NotFound(err) {
		return nil, Object{}, ErrNotFound
	}
	return body, Object{Key: key, Size: o.Size, ContentType: o.ContentType, Modified: o.LastModified}, err
}

func (s S3) Range(ctx context.Context, key string, offset, length int64) (io.ReadCloser, error) {
	body, err := s.Client.OpenRange(ctx, key, offset, length)
	if s3.NotFound(err) {
		return nil, ErrNotFound
	}
	return body, err
}

func (s S3) Stat(ctx context.Context, key string) (Object, error) {
	o, err := s.Client.Head(ctx, key)
	if s3.NotFound(err) {
		return Object{}, ErrNotFound
	}
	return Object{Key: key, Size: o.Size, ContentType: o.ContentType, Modified: o.LastModified}, err
}

func (s S3) Delete(ctx context.Context, key string) error { return s.Client.Delete(ctx, key) }

func (s S3) List(ctx context.Context, prefix, page string, limit int) ([]Object, string, error) {
	list, next, err := s.Client.List(ctx, prefix, page, limit)
	out := make([]Object, 0, len(list))
	for _, o := range list {
		out = append(out, Object{Key: o.Key, Size: o.Size, Modified: o.LastModified})
	}
	return out, next, err
}
