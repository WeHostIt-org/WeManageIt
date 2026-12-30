// Package fakestore serves in-memory stand-ins for Amazon S3 (path style),
// Azure Blob Storage and Google Cloud Storage, for tests. They check that
// requests carry the expected kind of credentials, not their signatures.
package fakestore

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type object struct {
	data        []byte
	contentType string
	modified    time.Time
}

// Bucket is the objects a fake holds.
type Bucket struct {
	mu      sync.Mutex
	objects map[string]object
}

func newBucket() *Bucket { return &Bucket{objects: map[string]object{}} }

// Keys lists the keys held, sorted.
func (b *Bucket) Keys() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	keys := make([]string, 0, len(b.objects))
	for k := range b.objects {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Get returns an object's content.
func (b *Bucket) Get(key string) ([]byte, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	o, ok := b.objects[key]
	return o.data, ok
}

func (b *Bucket) obj(key string) object {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.objects[key]
}

// Put stores a file, as somebody outside WeManageIt would.
func (b *Bucket) Put(key string, data []byte) {
	b.put(key, bytes.NewReader(data), "")
}

func (b *Bucket) put(key string, r io.Reader, contentType string) {
	data, _ := io.ReadAll(r)
	b.mu.Lock()
	b.objects[key] = object{data: data, contentType: contentType, modified: time.Now().UTC().Truncate(time.Second)}
	b.mu.Unlock()
}

// page lists keys under prefix after marker, at most limit.
func (b *Bucket) page(prefix, after string, limit int) (keys []string, more bool) {
	for _, k := range b.Keys() {
		if !strings.HasPrefix(k, prefix) || k <= after {
			continue
		}
		if len(keys) == limit {
			return keys, true
		}
		keys = append(keys, k)
	}
	return keys, false
}

func limitOf(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 {
		return 1000
	}
	return n
}

// S3 serves bucket "bucket" path style; requests must be signed with
// access key "access".
func S3(t testing.TB) (endpoint string, b *Bucket) {
	b = newBucket()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Authorization"), "Credential=access/") {
			w.WriteHeader(403)
			return
		}
		path := strings.TrimPrefix(r.URL.Path, "/bucket")
		key := strings.TrimPrefix(path, "/")
		switch {
		case r.Method == "GET" && key == "" && r.URL.Query().Get("list-type") == "2":
			q := r.URL.Query()
			keys, more := b.page(q.Get("prefix"), q.Get("continuation-token"), limitOf(q.Get("max-keys")))
			var out strings.Builder
			out.WriteString(`<ListBucketResult>`)
			for _, k := range keys {
				o := b.obj(k)
				fmt.Fprintf(&out, `<Contents><Key>%s</Key><Size>%d</Size><LastModified>%s</LastModified></Contents>`, xmlText(k), len(o.data), o.modified.Format(time.RFC3339))
			}
			fmt.Fprintf(&out, `<IsTruncated>%v</IsTruncated>`, more)
			if more {
				fmt.Fprintf(&out, `<NextContinuationToken>%s</NextContinuationToken>`, xmlText(keys[len(keys)-1]))
			}
			out.WriteString(`</ListBucketResult>`)
			io.WriteString(w, out.String())
		case r.Method == "PUT":
			b.put(key, r.Body, r.Header.Get("Content-Type"))
		case r.Method == "GET" || r.Method == "HEAD":
			b.mu.Lock()
			o, ok := b.objects[key]
			b.mu.Unlock()
			if !ok {
				w.WriteHeader(404)
				return
			}
			w.Header().Set("Content-Type", o.contentType)
			http.ServeContent(w, r, "", o.modified, bytes.NewReader(o.data))
		case r.Method == "DELETE":
			b.mu.Lock()
			delete(b.objects, key)
			b.mu.Unlock()
			w.WriteHeader(204)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL, b
}

func xmlText(s string) string {
	var out strings.Builder
	xml.EscapeText(&out, []byte(s))
	return out.String()
}

// Azure serves container "container" of account "account"; requests must
// carry a Shared Key for the account.
func Azure(t testing.TB) (endpoint string, b *Bucket) {
	b = newBucket()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "SharedKey account:") || r.Header.Get("x-ms-version") == "" {
			w.WriteHeader(403)
			return
		}
		rest := strings.TrimPrefix(r.URL.EscapedPath(), "/container")
		key, _ := url.PathUnescape(strings.TrimPrefix(rest, "/"))
		q := r.URL.Query()
		switch {
		case r.Method == "GET" && key == "" && q.Get("comp") == "list":
			keys, more := b.page(q.Get("prefix"), q.Get("marker"), limitOf(q.Get("maxresults")))
			var out strings.Builder
			out.WriteString(`<EnumerationResults><Blobs>`)
			for _, k := range keys {
				o := b.obj(k)
				fmt.Fprintf(&out, `<Blob><Name>%s</Name><Properties><Content-Length>%d</Content-Length><Content-Type>%s</Content-Type><Last-Modified>%s</Last-Modified></Properties></Blob>`,
					xmlText(k), len(o.data), xmlText(o.contentType), o.modified.Format(http.TimeFormat))
			}
			out.WriteString(`</Blobs>`)
			if more {
				fmt.Fprintf(&out, `<NextMarker>%s</NextMarker>`, xmlText(keys[len(keys)-1]))
			}
			out.WriteString(`</EnumerationResults>`)
			io.WriteString(w, out.String())
		case r.Method == "PUT":
			if r.Header.Get("x-ms-blob-type") != "BlockBlob" {
				w.WriteHeader(400)
				return
			}
			b.put(key, r.Body, r.Header.Get("Content-Type"))
			w.WriteHeader(201)
		case r.Method == "GET" || r.Method == "HEAD":
			b.mu.Lock()
			o, ok := b.objects[key]
			b.mu.Unlock()
			if !ok {
				w.WriteHeader(404)
				io.WriteString(w, "<Error><Code>BlobNotFound</Code></Error>")
				return
			}
			w.Header().Set("Content-Type", o.contentType)
			if rng := r.Header.Get("x-ms-range"); rng != "" {
				r.Header.Set("Range", rng)
			}
			http.ServeContent(w, r, "", o.modified, bytes.NewReader(o.data))
		case r.Method == "DELETE":
			b.mu.Lock()
			_, ok := b.objects[key]
			delete(b.objects, key)
			b.mu.Unlock()
			if !ok {
				w.WriteHeader(404)
				return
			}
			w.WriteHeader(202)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL, b
}

// GCS serves bucket "bucket" and an OAuth token endpoint; key is a
// service account key whose token URI points at it.
func GCS(t testing.TB) (endpoint, key string, b *Bucket) {
	b = newBucket()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			r.ParseForm()
			if r.Form.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" || r.Form.Get("assertion") == "" {
				w.WriteHeader(400)
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"access_token": "gcs-token", "token_type": "Bearer", "expires_in": 3600})
			return
		}
		if r.Header.Get("Authorization") != "Bearer gcs-token" {
			w.WriteHeader(401)
			return
		}
		meta := func(k string, o object) map[string]string {
			return map[string]string{"name": k, "size": strconv.Itoa(len(o.data)), "contentType": o.contentType, "updated": o.modified.Format(time.RFC3339Nano)}
		}
		switch {
		case r.Method == "POST" && r.URL.Path == "/upload/storage/v1/b/bucket/o":
			b.put(r.URL.Query().Get("name"), r.Body, r.Header.Get("Content-Type"))
			json.NewEncoder(w).Encode(map[string]string{"name": r.URL.Query().Get("name")})
		case r.Method == "GET" && r.URL.Path == "/storage/v1/b/bucket/o":
			q := r.URL.Query()
			keys, more := b.page(q.Get("prefix"), q.Get("pageToken"), limitOf(q.Get("maxResults")))
			items := []map[string]string{}
			for _, k := range keys {
				items = append(items, meta(k, b.obj(k)))
			}
			out := map[string]any{"items": items}
			if more {
				out["nextPageToken"] = keys[len(keys)-1]
			}
			json.NewEncoder(w).Encode(out)
		case strings.HasPrefix(r.URL.Path, "/storage/v1/b/bucket/o/"):
			k := strings.TrimPrefix(r.URL.Path, "/storage/v1/b/bucket/o/")
			b.mu.Lock()
			o, ok := b.objects[k]
			if ok && r.Method == "DELETE" {
				delete(b.objects, k)
			}
			b.mu.Unlock()
			switch {
			case !ok:
				w.WriteHeader(404)
			case r.Method == "DELETE":
				w.WriteHeader(204)
			case r.URL.Query().Get("alt") == "media":
				w.Header().Set("Content-Type", o.contentType)
				http.ServeContent(w, r, "", o.modified, bytes.NewReader(o.data))
			default:
				json.NewEncoder(w).Encode(meta(k, o))
			}
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	pk, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, _ := x509.MarshalPKCS8PrivateKey(pk)
	k, _ := json.Marshal(map[string]string{
		"type": "service_account", "project_id": "test", "private_key_id": "1",
		"private_key":  string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		"client_email": "test@test.iam.gserviceaccount.com", "client_id": "1", "token_uri": srv.URL + "/token",
	})
	return srv.URL, string(k), b
}
