package objectstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

// GCS is a Google Cloud Storage bucket, reached with a service account
// key through the JSON API.
type GCS struct {
	Bucket string
	// Key is the service account key (JSON).
	Key string
	// Endpoint defaults to https://storage.googleapis.com.
	Endpoint string
	HTTP     *http.Client
}

func (g GCS) client(ctx context.Context) (*http.Client, error) {
	if g.HTTP != nil {
		ctx = context.WithValue(ctx, oauth2.HTTPClient, g.HTTP)
	}
	creds, err := google.CredentialsFromJSON(ctx, []byte(g.Key), "https://www.googleapis.com/auth/devstorage.read_write")
	if err != nil {
		return nil, errors.New("The service account key could not be read")
	}
	return oauth2.NewClient(ctx, creds.TokenSource), nil
}

func (g GCS) base() string {
	if g.Endpoint != "" {
		return strings.TrimRight(g.Endpoint, "/")
	}
	return "https://storage.googleapis.com"
}

func (g GCS) send(ctx context.Context, method, u string, body io.Reader, size int64, contentType string, headers ...string) (*http.Response, error) {
	c, err := g.client(ctx)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.ContentLength = size
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode == 404 {
		res.Body.Close()
		return nil, ErrNotFound
	}
	if res.StatusCode >= 300 {
		defer res.Body.Close()
		var e struct {
			Error struct{ Message string }
		}
		b, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		_ = json.Unmarshal(b, &e)
		return nil, fmt.Errorf("Google Cloud Storage %d %s", res.StatusCode, e.Error.Message)
	}
	return res, nil
}

func (g GCS) object(key string) string {
	return g.base() + "/storage/v1/b/" + url.PathEscape(g.Bucket) + "/o/" + url.PathEscape(key)
}

func (g GCS) Put(ctx context.Context, key string, body io.Reader, size int64, contentType string) error {
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	u := g.base() + "/upload/storage/v1/b/" + url.PathEscape(g.Bucket) + "/o?uploadType=media&name=" + url.QueryEscape(key)
	res, err := g.send(ctx, "POST", u, body, size, contentType)
	if err != nil {
		return err
	}
	res.Body.Close()
	return nil
}

type gcsObject struct {
	Name        string `json:"name"`
	Size        string `json:"size"`
	ContentType string `json:"contentType"`
	Updated     string `json:"updated"`
}

func (o gcsObject) object() Object {
	size, _ := strconv.ParseInt(o.Size, 10, 64)
	updated, _ := time.Parse(time.RFC3339Nano, o.Updated)
	return Object{Key: o.Name, Size: size, ContentType: o.ContentType, Modified: updated}
}

func (g GCS) Get(ctx context.Context, key string) (io.ReadCloser, Object, error) {
	res, err := g.send(ctx, "GET", g.object(key), nil, 0, "")
	if err != nil {
		return nil, Object{}, err
	}
	var meta gcsObject
	err = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&meta)
	res.Body.Close()
	if err != nil {
		return nil, Object{}, errors.New("The object's metadata could not be read")
	}
	res, err = g.send(ctx, "GET", g.object(key)+"?alt=media", nil, 0, "")
	if err != nil {
		return nil, Object{}, err
	}
	return res.Body, meta.object(), nil
}

func (g GCS) Range(ctx context.Context, key string, offset, length int64) (io.ReadCloser, error) {
	res, err := g.send(ctx, "GET", g.object(key)+"?alt=media", nil, 0, "", "Range", byteRange(offset, length))
	if err != nil {
		return nil, err
	}
	return partial(res, offset, length)
}

func (g GCS) Stat(ctx context.Context, key string) (Object, error) {
	res, err := g.send(ctx, "GET", g.object(key), nil, 0, "")
	if err != nil {
		return Object{}, err
	}
	defer res.Body.Close()
	var meta gcsObject
	if err = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&meta); err != nil {
		return Object{}, err
	}
	o := meta.object()
	o.Key = key
	return o, nil
}

func (g GCS) Delete(ctx context.Context, key string) error {
	res, err := g.send(ctx, "DELETE", g.object(key), nil, 0, "")
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	res.Body.Close()
	return nil
}

func (g GCS) List(ctx context.Context, prefix, page string, limit int) ([]Object, string, error) {
	q := url.Values{"maxResults": {strconv.Itoa(limit)}}
	if prefix != "" {
		q.Set("prefix", prefix)
	}
	if page != "" {
		q.Set("pageToken", page)
	}
	res, err := g.send(ctx, "GET", g.base()+"/storage/v1/b/"+url.PathEscape(g.Bucket)+"/o?"+q.Encode(), nil, 0, "")
	if err != nil {
		return nil, "", err
	}
	defer res.Body.Close()
	var out struct {
		Items         []gcsObject `json:"items"`
		NextPageToken string      `json:"nextPageToken"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 8<<20)).Decode(&out); err != nil {
		return nil, "", errors.New("The Google Cloud Storage listing could not be read")
	}
	list := make([]Object, 0, len(out.Items))
	for _, o := range out.Items {
		list = append(list, o.object())
	}
	return list, out.NextPageToken, nil
}
