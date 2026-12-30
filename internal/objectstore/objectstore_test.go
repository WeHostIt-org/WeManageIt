package objectstore_test

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"wemanageit/internal/objectstore"
	"wemanageit/internal/objectstore/fakestore"
	"wemanageit/internal/s3"
)

// TestStores runs the same contract against each store's stand-in.
func TestStores(t *testing.T) {
	s3URL, _ := fakestore.S3(t)
	azureURL, _ := fakestore.Azure(t)
	gcsURL, gcsKey, _ := fakestore.GCS(t)
	stores := map[string]objectstore.Store{
		"s3":    objectstore.S3{Client: &s3.Client{Endpoint: s3URL, Bucket: "bucket", AccessKey: "access", SecretKey: "secret", PathStyle: true}},
		"azure": objectstore.Azure{Account: "account", Key: "a2V5LWZvci10ZXN0cw==", Container: "container", Endpoint: azureURL},
		"gcs":   objectstore.GCS{Bucket: "bucket", Key: gcsKey, Endpoint: gcsURL},
	}
	for name, store := range stores {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			for _, key := range []string{"reports/2026/a b.csv", "reports/2026/c.json", "reports/x.txt", "other.txt"} {
				if err := store.Put(ctx, key, strings.NewReader("data:"+key), int64(len("data:"+key)), "text/plain"); err != nil {
					t.Fatalf("put %s: %v", key, err)
				}
			}
			body, o, err := store.Get(ctx, "reports/2026/a b.csv")
			if err != nil {
				t.Fatal(err)
			}
			data, _ := io.ReadAll(body)
			body.Close()
			if string(data) != "data:reports/2026/a b.csv" || o.ContentType != "text/plain" || o.Key != "reports/2026/a b.csv" {
				t.Fatalf("get %q %+v", data, o)
			}
			if _, _, err = store.Get(ctx, "missing"); !errors.Is(err, objectstore.ErrNotFound) {
				t.Fatalf("missing %v", err)
			}
			if o, err = store.Stat(ctx, "reports/2026/a b.csv"); err != nil || o.Size != int64(len(data)) || o.ContentType != "text/plain" {
				t.Fatalf("stat %+v %v", o, err)
			}
			if _, err = store.Stat(ctx, "missing"); !errors.Is(err, objectstore.ErrNotFound) {
				t.Fatalf("stat of a missing object %v", err)
			}
			part, err := store.Range(ctx, "reports/2026/a b.csv", 5, 7)
			if err != nil {
				t.Fatal(err)
			}
			data, _ = io.ReadAll(part)
			part.Close()
			if string(data) != "reports" {
				t.Fatalf("range %q", data)
			}
			page, next, err := store.List(ctx, "reports/", "", 2)
			if err != nil || len(page) != 2 || next == "" || page[0].Key != "reports/2026/a b.csv" || page[0].Size != int64(len("data:reports/2026/a b.csv")) {
				t.Fatalf("first page %+v %q %v", page, next, err)
			}
			rest, next, err := store.List(ctx, "reports/", next, 2)
			if err != nil || len(rest) != 1 || next != "" || rest[0].Key != "reports/x.txt" {
				t.Fatalf("second page %+v %q %v", rest, next, err)
			}
			if err = store.Delete(ctx, "reports/x.txt"); err != nil {
				t.Fatal(err)
			}
			if err = store.Delete(ctx, "reports/x.txt"); err != nil {
				t.Fatalf("deleting twice %v", err)
			}
			all, _, _ := store.List(ctx, "", "", 100)
			if len(all) != 3 {
				t.Fatalf("after delete %+v", all)
			}
		})
	}
}
