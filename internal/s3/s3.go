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

func (c *Client) do(ctx context.Context, method, key string, body io.Reader, size int64, contentType string, headers ...string) (*http.Response, error) {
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
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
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
		return nil, errorOf(res.StatusCode, b)
	}
	return res, nil
}

// errorOf reads an S3 error document.
func errorOf(status int, b []byte) *Error {
	e := &Error{Status: status}
	if i := strings.Index(string(b), "<Code>"); i >= 0 {
		rest := string(b[i+6:])
		e.Code, _, _ = strings.Cut(rest, "</Code>")
	}
	if i := strings.Index(string(b), "<Message>"); i >= 0 {
		rest := string(b[i+9:])
		e.Message, _, _ = strings.Cut(rest, "</Message>")
	}
	return e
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
	// ETag is the object's entity tag, without quotes.
	ETag string
}

// Open opens an object with its size, type and modification time.
func (c *Client) Open(ctx context.Context, key string) (io.ReadCloser, Object, error) {
	res, err := c.do(ctx, "GET", key, nil, 0, "")
	if err != nil {
		return nil, Object{}, err
	}
	return res.Body, objectOf(key, res), nil
}

// OpenRange opens length bytes of an object from offset on.
func (c *Client) OpenRange(ctx context.Context, key string, offset, length int64) (io.ReadCloser, error) {
	res, err := c.do(ctx, "GET", key, nil, 0, "", "Range", fmt.Sprintf("bytes=%d-%d", offset, offset+length-1))
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusPartialContent {
		// The whole object: skip to the range.
		if _, err = io.CopyN(io.Discard, res.Body, offset); err != nil {
			res.Body.Close()
			return nil, err
		}
	}
	return struct {
		io.Reader
		io.Closer
	}{io.LimitReader(res.Body, length), res.Body}, nil
}

func objectOf(key string, res *http.Response) Object {
	o := Object{Key: key, Size: res.ContentLength, ContentType: res.Header.Get("Content-Type"), ETag: strings.Trim(res.Header.Get("ETag"), `"`)}
	o.LastModified, _ = http.ParseTime(res.Header.Get("Last-Modified"))
	return o
}

// Head reads an object's metadata.
func (c *Client) Head(ctx context.Context, key string) (Object, error) {
	res, err := c.do(ctx, "HEAD", key, nil, 0, "")
	if err != nil {
		return Object{}, err
	}
	res.Body.Close()
	return objectOf(key, res), nil
}

// List lists up to max objects whose keys start with prefix, in key
// order, after the continuation token from an earlier page; next is empty
// on the last page.
func (c *Client) List(ctx context.Context, prefix, token string, max int) (objects []Object, next string, err error) {
	l, err := c.ListObjects(ctx, ListOptions{Prefix: prefix, Token: token, Max: max})
	return l.Objects, l.Next, err
}

// ListOptions choose a page of a listing.
type ListOptions struct {
	Prefix string
	// Delimiter groups the keys that share a prefix up to it, such as "/",
	// into Prefixes.
	Delimiter string
	// Token continues an earlier page; Max is at most 1000.
	Token string
	Max   int
}

// Listing is a page of objects; Next is empty on the last page.
type Listing struct {
	Objects  []Object
	Prefixes []string
	Next     string
}

// ListObjects lists a page of the objects whose keys start with a prefix,
// in key order.
func (c *Client) ListObjects(ctx context.Context, o ListOptions) (Listing, error) {
	max := o.Max
	if max <= 0 || max > 1000 {
		max = 1000
	}
	u, err := url.Parse(strings.TrimRight(c.Endpoint, "/"))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return Listing{}, errors.New("Use an http or https S3 endpoint")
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
	if o.Prefix != "" {
		q.Set("prefix", o.Prefix)
	}
	if o.Token != "" {
		q.Set("continuation-token", o.Token)
	}
	if o.Delimiter != "" {
		q.Set("delimiter", o.Delimiter)
	}
	u.RawQuery = strings.ReplaceAll(q.Encode(), "+", "%20")
	req, err := http.NewRequestWithContext(ctx, "GET", u.String(), nil)
	if err != nil {
		return Listing{}, err
	}
	c.sign(req)
	client := c.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	res, err := client.Do(req)
	if err != nil {
		return Listing{}, err
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if res.StatusCode >= 300 {
		return Listing{}, errorOf(res.StatusCode, body)
	}
	var out struct {
		Contents []struct {
			Key          string
			Size         int64
			LastModified time.Time
			ETag         string
		}
		CommonPrefixes []struct {
			Prefix string
		}
		IsTruncated           bool
		NextContinuationToken string
	}
	if err := xml.Unmarshal(body, &out); err != nil {
		return Listing{}, errors.New("The S3 listing could not be read")
	}
	var l Listing
	for _, e := range out.Contents {
		l.Objects = append(l.Objects, Object{Key: e.Key, Size: e.Size, LastModified: e.LastModified, ETag: strings.Trim(e.ETag, `"`)})
	}
	for _, p := range out.CommonPrefixes {
		l.Prefixes = append(l.Prefixes, p.Prefix)
	}
	if out.IsTruncated {
		l.Next = out.NextContinuationToken
	}
	return l, nil
}

// Copy copies an object of the bucket to another key of it.
func (c *Client) Copy(ctx context.Context, from, to string) error {
	res, err := c.do(ctx, "PUT", to, nil, 0, "", "x-amz-copy-source", "/"+c.Bucket+"/"+escapePath(from))
	if err != nil {
		return err
	}
	defer res.Body.Close()
	// A copy can fail after its 200 was sent: the error is then the body.
	b, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if strings.Contains(string(b), "<Error>") {
		return errorOf(500, b)
	}
	return nil
}

// Presign makes a URL that lets whoever holds it GET or PUT one object
// until it expires (1 second to 7 days), without the keys.
func (c *Client) Presign(method, key string, expires time.Duration) (string, error) {
	if method != "GET" && method != "PUT" {
		return "", errors.New("Presign GET or PUT")
	}
	if expires < time.Second || expires > 7*24*time.Hour {
		return "", errors.New("A presigned URL lasts 1 second to 7 days")
	}
	u, err := c.object(key)
	if err != nil {
		return "", err
	}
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
	scope := day + "/" + region + "/s3/aws4_request"
	q := map[string]string{"X-Amz-Algorithm": "AWS4-HMAC-SHA256", "X-Amz-Credential": c.AccessKey + "/" + scope, "X-Amz-Date": amzDate,
		"X-Amz-Expires": fmt.Sprint(int(expires.Seconds())), "X-Amz-SignedHeaders": "host"}
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, url.QueryEscape(k)+"="+strings.ReplaceAll(url.QueryEscape(q[k]), "+", "%20"))
	}
	query := strings.Join(parts, "&")
	canonical := strings.Join([]string{method, u.EscapedPath(), query, "host:" + u.Host + "\n", "host", "UNSIGNED-PAYLOAD"}, "\n")
	digest := sha256.Sum256([]byte(canonical))
	toSign := "AWS4-HMAC-SHA256\n" + amzDate + "\n" + scope + "\n" + hex.EncodeToString(digest[:])
	signing := hmacSHA256(hmacSHA256(hmacSHA256(hmacSHA256([]byte("AWS4"+c.SecretKey), day), region), "s3"), "aws4_request")
	u.RawQuery = query + "&X-Amz-Signature=" + hex.EncodeToString(hmacSHA256(signing, toSign))
	return u.String(), nil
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
