// Package s3 is a small client for S3-compatible object storage: HEAD, GET,
// PUT and DELETE of single objects, signed with AWS Signature Version 4.
package s3

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// Client reaches one bucket.
type Client struct {
	// Endpoint is the service URL, such as https://s3.eu-west-1.amazonaws.com
	// or http://minio:9000.
	Endpoint  string
	Region    string
	Bucket    string
	AccessKey string
	SecretKey string
	// PathStyle addresses the bucket in the path (endpoint/bucket/key), as
	// MinIO and most self-hosted services expect; otherwise the bucket is
	// part of the host name.
	PathStyle bool
	HTTP      *http.Client
	// Now is the signing clock; nil uses time.Now.
	Now func() time.Time
}

// Error is a non-success response.
type Error struct {
	Status  int
	Code    string
	Message string
}

func (e *Error) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("S3 %d %s: %s", e.Status, e.Code, e.Message)
	}
	return fmt.Sprintf("S3 %d", e.Status)
}

// NotFound reports whether err is a missing object or bucket.
func NotFound(err error) bool {
	var e *Error
	return errors.As(err, &e) && e.Status == 404
}

func (c *Client) object(key string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimRight(c.Endpoint, "/"))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, errors.New("Use an http or https S3 endpoint")
	}
	// Path holds the key as is and RawPath its encoding, so the key is
	// encoded exactly once on the wire and in the signature.
	base := strings.TrimRight(u.Path, "/")
	if c.PathStyle {
		base += "/" + c.Bucket
	} else {
		u.Host = c.Bucket + "." + u.Host
	}
	u.Path = base + "/" + key
	u.RawPath = escapePath(base) + "/" + escapePath(key)
	return u, nil
}

// escapePath encodes an object key as SigV4 expects: every byte except
// unreserved characters and the slashes between segments.
func escapePath(key string) string {
	var b strings.Builder
	for i := 0; i < len(key); i++ {
		c := key[i]
		if c == '/' || c == '-' || c == '_' || c == '.' || c == '~' || ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') || ('0' <= c && c <= '9') {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func hmacSHA256(key []byte, s string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(s))
	return h.Sum(nil)
}

// sign adds SigV4 headers. The payload is not hashed (UNSIGNED-PAYLOAD),
// so bodies can stream; TLS protects them in transit.
func (c *Client) sign(req *http.Request) {
	now := time.Now
	if c.Now != nil {
		now = c.Now
	}
	t := now().UTC()
	region := c.Region
	if region == "" {
		region = "us-east-1"
	}
	amzDate, day := t.Format("20060102T150405Z"), t.Format("20060102")
	req.Header.Set("x-amz-date", amzDate)
	req.Header.Set("x-amz-content-sha256", "UNSIGNED-PAYLOAD")
	names := []string{"host"}
	for k := range req.Header {
		if l := strings.ToLower(k); strings.HasPrefix(l, "x-amz-") || l == "content-type" {
			names = append(names, l)
		}
	}
	sort.Strings(names)
	var canonicalHeaders strings.Builder
	for _, n := range names {
		v := req.Host
		if n != "host" {
			v = strings.TrimSpace(req.Header.Get(n))
		} else if v == "" {
			v = req.URL.Host
		}
		canonicalHeaders.WriteString(n + ":" + v + "\n")
	}
	signed := strings.Join(names, ";")
	query := req.URL.Query()
	keys := make([]string, 0, len(query))
	for k := range query {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var q []string
	for _, k := range keys {
		for _, v := range query[k] {
			q = append(q, url.QueryEscape(k)+"="+strings.ReplaceAll(url.QueryEscape(v), "+", "%20"))
		}
	}
	canonical := strings.Join([]string{req.Method, req.URL.EscapedPath(), strings.Join(q, "&"), canonicalHeaders.String(), signed, "UNSIGNED-PAYLOAD"}, "\n")
	digest := sha256.Sum256([]byte(canonical))
	scope := day + "/" + region + "/s3/aws4_request"
	toSign := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + hex.EncodeToString(digest[:])
	key := hmacSHA256(hmacSHA256(hmacSHA256(hmacSHA256([]byte("AWS4"+c.SecretKey), day), region), "s3"), "aws4_request")
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+c.AccessKey+"/"+scope+", SignedHeaders="+signed+", Signature="+hex.EncodeToString(hmacSHA256(key, toSign)))
}

func (c *Client) do(ctx context.Context, method, key string, body io.Reader, size int64, contentType string) (*http.Response, error) {
	u, err := c.object(key)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.ContentLength = size
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	c.sign(req)
	client := c.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode >= 300 {
		defer res.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		e := &Error{Status: res.StatusCode}
		if i := strings.Index(string(b), "<Code>"); i >= 0 {
			rest := string(b[i+6:])
			e.Code, _, _ = strings.Cut(rest, "</Code>")
		}
		if i := strings.Index(string(b), "<Message>"); i >= 0 {
			rest := string(b[i+9:])
			e.Message, _, _ = strings.Cut(rest, "</Message>")
		}
		return nil, e
	}
	return res, nil
}

// Exists reports whether an object exists.
func (c *Client) Exists(ctx context.Context, key string) (bool, error) {
	res, err := c.do(ctx, "HEAD", key, nil, 0, "")
	if NotFound(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	res.Body.Close()
	return true, nil
}

// Get opens an object.
func (c *Client) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	res, err := c.do(ctx, "GET", key, nil, 0, "")
	if err != nil {
		return nil, err
	}
	return res.Body, nil
}

// Object is an object's key and metadata.
type Object struct {
	Key          string
	Size         int64
	ContentType  string
	LastModified time.Time
}

// Open opens an object with its size, type and modification time.
func (c *Client) Open(ctx context.Context, key string) (io.ReadCloser, Object, error) {
	res, err := c.do(ctx, "GET", key, nil, 0, "")
	if err != nil {
		return nil, Object{}, err
	}
	o := Object{Key: key, Size: res.ContentLength, ContentType: res.Header.Get("Content-Type")}
	o.LastModified, _ = http.ParseTime(res.Header.Get("Last-Modified"))
	return res.Body, o, nil
}

// List lists up to max objects whose keys start with prefix, in key
// order, after the continuation token from an earlier page; next is empty
// on the last page.
func (c *Client) List(ctx context.Context, prefix, token string, max int) (objects []Object, next string, err error) {
	u, err := url.Parse(strings.TrimRight(c.Endpoint, "/"))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, "", errors.New("Use an http or https S3 endpoint")
	}
	if c.PathStyle {
		u.Path = strings.TrimRight(u.Path, "/") + "/" + c.Bucket
	} else {
		u.Host = c.Bucket + "." + u.Host
	}
	if u.Path == "" {
		u.Path = "/"
	}
	q := url.Values{"list-type": {"2"}, "max-keys": {fmt.Sprint(max)}}
	if prefix != "" {
		q.Set("prefix", prefix)
	}
	if token != "" {
		q.Set("continuation-token", token)
	}
	u.RawQuery = strings.ReplaceAll(q.Encode(), "+", "%20")
	req, err := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if err != nil {
		return nil, "", err
	}
	c.sign(req)
	client := c.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if res.StatusCode >= 300 {
		return nil, "", &Error{Status: res.StatusCode}
	}
	var out struct {
		Contents []struct {
			Key          string
			Size         int64
			LastModified time.Time
		}
		IsTruncated           bool
		NextContinuationToken string
	}
	if err := xml.Unmarshal(body, &out); err != nil {
		return nil, "", errors.New("The S3 listing could not be read")
	}
	for _, o := range out.Contents {
		objects = append(objects, Object{Key: o.Key, Size: o.Size, LastModified: o.LastModified})
	}
	if out.IsTruncated {
		next = out.NextContinuationToken
	}
	return objects, next, nil
}

// Put stores an object of a known size.
func (c *Client) Put(ctx context.Context, key string, body io.Reader, size int64, contentType string) error {
	res, err := c.do(ctx, "PUT", key, body, size, contentType)
	if err != nil {
		return err
	}
	res.Body.Close()
	return nil
}

// Delete removes an object; a missing one is not an error.
func (c *Client) Delete(ctx context.Context, key string) error {
	res, err := c.do(ctx, "DELETE", key, nil, 0, "")
	if NotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	res.Body.Close()
	return nil
}
