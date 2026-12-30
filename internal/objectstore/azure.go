package objectstore

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Azure is a container in an Azure storage account, authenticated with
// the account key (Shared Key).
type Azure struct {
	Account   string
	Key       string
	Container string
	// Endpoint defaults to https://<account>.blob.core.windows.net.
	Endpoint string
	HTTP     *http.Client
	Now      func() time.Time
}

const azureVersion = "2021-08-06"

func (a Azure) base() string {
	if a.Endpoint != "" {
		return strings.TrimRight(a.Endpoint, "/")
	}
	return "https://" + a.Account + ".blob.core.windows.net"
}

// do sends a signed request for a blob ("" for the container).
func (a Azure) do(ctx context.Context, method, blob string, query url.Values, body io.Reader, size int64, contentType string, headers map[string]string) (*http.Response, error) {
	key, err := base64.StdEncoding.DecodeString(a.Key)
	if err != nil {
		return nil, errors.New("The account key is not base64")
	}
	path := "/" + a.Container
	if blob != "" {
		path += "/" + escapeKey(blob)
	}
	u, err := url.Parse(a.base() + path)
	if err != nil || u.Host == "" {
		return nil, errors.New("Use an http or https Blob endpoint")
	}
	u.RawQuery = query.Encode()
	req, err := http.NewRequestWithContext(ctx, method, u.String(), body)
	if err != nil {
		return nil, err
	}
	now := time.Now
	if a.Now != nil {
		now = a.Now
	}
	req.Header.Set("x-ms-date", now().UTC().Format(http.TimeFormat))
	req.Header.Set("x-ms-version", azureVersion)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	length := ""
	if body != nil {
		req.ContentLength = size
		if size > 0 {
			length = strconv.FormatInt(size, 10)
		}
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	// Canonicalized headers: x-ms-*, lower case, sorted.
	var names []string
	for k := range req.Header {
		if l := strings.ToLower(k); strings.HasPrefix(l, "x-ms-") {
			names = append(names, l)
		}
	}
	sort.Strings(names)
	var canonical strings.Builder
	for _, n := range names {
		canonical.WriteString(n + ":" + strings.TrimSpace(req.Header.Get(n)) + "\n")
	}
	// Canonicalized resource: /account/path, then each query parameter in
	// lower case, sorted.
	resource := "/" + a.Account + u.EscapedPath()
	params := []string{}
	for k := range query {
		params = append(params, strings.ToLower(k))
	}
	sort.Strings(params)
	for _, p := range params {
		values := append([]string{}, query[p]...)
		sort.Strings(values)
		resource += "\n" + p + ":" + strings.Join(values, ",")
	}
	toSign := strings.Join([]string{method, "", "", length, "", contentType, "", "", "", "", "", ""}, "\n") + "\n" + canonical.String() + resource
	h := hmac.New(sha256.New, key)
	h.Write([]byte(toSign))
	req.Header.Set("Authorization", "SharedKey "+a.Account+":"+base64.StdEncoding.EncodeToString(h.Sum(nil)))
	client := a.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode == 404 {
		res.Body.Close()
		return nil, ErrNotFound
	}
	if res.StatusCode >= 300 {
		defer res.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		code := ""
		if i := strings.Index(string(b), "<Code>"); i >= 0 {
			code, _, _ = strings.Cut(string(b[i+6:]), "</Code>")
		}
		return nil, fmt.Errorf("Azure Blob %d %s", res.StatusCode, code)
	}
	return res, nil
}

func (a Azure) Put(ctx context.Context, key string, body io.Reader, size int64, contentType string) error {
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	res, err := a.do(ctx, "PUT", key, url.Values{}, body, size, contentType, map[string]string{"x-ms-blob-type": "BlockBlob"})
	if err != nil {
		return err
	}
	res.Body.Close()
	return nil
}

func (a Azure) Get(ctx context.Context, key string) (io.ReadCloser, Object, error) {
	res, err := a.do(ctx, "GET", key, url.Values{}, nil, 0, "", nil)
	if err != nil {
		return nil, Object{}, err
	}
	o := Object{Key: key, Size: res.ContentLength, ContentType: res.Header.Get("Content-Type")}
	o.Modified, _ = http.ParseTime(res.Header.Get("Last-Modified"))
	return res.Body, o, nil
}

func (a Azure) Range(ctx context.Context, key string, offset, length int64) (io.ReadCloser, error) {
	res, err := a.do(ctx, "GET", key, url.Values{}, nil, 0, "", map[string]string{"x-ms-range": byteRange(offset, length)})
	if err != nil {
		return nil, err
	}
	return partial(res, offset, length)
}

func (a Azure) Stat(ctx context.Context, key string) (Object, error) {
	res, err := a.do(ctx, "HEAD", key, url.Values{}, nil, 0, "", nil)
	if err != nil {
		return Object{}, err
	}
	res.Body.Close()
	o := Object{Key: key, Size: res.ContentLength, ContentType: res.Header.Get("Content-Type")}
	o.Modified, _ = http.ParseTime(res.Header.Get("Last-Modified"))
	return o, nil
}

func (a Azure) Delete(ctx context.Context, key string) error {
	res, err := a.do(ctx, "DELETE", key, url.Values{}, nil, 0, "", nil)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	res.Body.Close()
	return nil
}

func (a Azure) List(ctx context.Context, prefix, page string, limit int) ([]Object, string, error) {
	q := url.Values{"restype": {"container"}, "comp": {"list"}, "maxresults": {strconv.Itoa(limit)}}
	if prefix != "" {
		q.Set("prefix", prefix)
	}
	if page != "" {
		q.Set("marker", page)
	}
	res, err := a.do(ctx, "GET", "", q, nil, 0, "", nil)
	if err != nil {
		return nil, "", err
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	var out struct {
		Blobs struct {
			Blob []struct {
				Name       string
				Properties struct {
					Length       int64  `xml:"Content-Length"`
					ContentType  string `xml:"Content-Type"`
					LastModified string `xml:"Last-Modified"`
				}
			}
		}
		NextMarker string
	}
	if err := xml.Unmarshal(body, &out); err != nil {
		return nil, "", errors.New("The Azure listing could not be read")
	}
	list := make([]Object, 0, len(out.Blobs.Blob))
	for _, b := range out.Blobs.Blob {
		o := Object{Key: b.Name, Size: b.Properties.Length, ContentType: b.Properties.ContentType}
		o.Modified, _ = http.ParseTime(b.Properties.LastModified)
		list = append(list, o)
	}
	return list, out.NextMarker, nil
}

// escapeKey encodes a key's segments, keeping the slashes between them.
func escapeKey(key string) string {
	parts := strings.Split(key, "/")
	for i, p := range parts {
		parts[i] = strings.ReplaceAll(url.PathEscape(p), "+", "%2B")
	}
	return strings.Join(parts, "/")
}
