package secretref

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/netguard"
)

// Backend is an OpenBao or Vault backend with its credential opened: a
// token, or an AppRole secret ID when RoleID is set.
type Backend struct {
	ID        string
	Name      string
	Address   string
	Namespace string
	RoleID    string
	// CACert, when set, is the only authority trusted for Address (the
	// OpenBao add-on's own certificate, or a private CA).
	CACert     string
	Credential string
	// Managed is the OpenBao add-on installation the backend belongs to.
	Managed string
	Version int
}

// Meta describes a secret's current version.
type Meta struct {
	Version   int       `json:"version"`
	UpdatedAt time.Time `json:"updatedAt"`
	// id is the version in Azure and AWS, for Undo.
	id string
}

// Client talks to one backend.
type Client struct {
	B    Backend
	HTTP *http.Client
}

// HTTPClient, when set, replaces the client built for each backend
// (tests).
var HTTPClient *http.Client

// NewClient is a client for b; hc, when set, is used instead of one that
// trusts b.CACert.
func NewClient(b Backend, hc *http.Client) (*Client, error) {
	if hc == nil {
		hc = HTTPClient
	}
	if hc == nil {
		var err error
		if hc, err = Pinned(b.CACert); err != nil {
			return nil, &Error{Backend: b.Name, Reason: err.Error()}
		}
	}
	return &Client{B: b, HTTP: hc}, nil
}

// Pinned is an HTTP client that trusts only caPEM, or the system's
// authorities when it is empty. It never follows redirects, so a token
// stays with its server.
func Pinned(caPEM string) (*http.Client, error) {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	t.DialContext = netguard.GuardedDialer(true, 10*time.Second).DialContext
	if strings.TrimSpace(caPEM) != "" {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM([]byte(caPEM)) {
			return nil, errors.New("the CA certificate is not PEM")
		}
		t.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	return &http.Client{Transport: t, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, nil
}

const cancelled = "the request was cancelled"

// tokens caches AppRole client tokens until half their lease has passed.
var tokens sync.Map

type cachedToken struct {
	token string
	until time.Time
}

func (c *Client) fail(reason string, temporary bool) *Error {
	return &Error{Backend: c.B.Name, Reason: reason, Temporary: temporary, Managed: c.B.Managed != ""}
}

// Do sends one request to the backend's HTTP API with token (none when
// empty) and decodes a JSON answer into out (when not nil). Status 204
// and an empty body are fine.
func (c *Client) Do(ctx context.Context, method, path, token string, body, out any) error {
	var reader io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(c.B.Address, "/")+"/v1/"+strings.TrimLeft(path, "/"), reader)
	if err != nil {
		return c.fail("the address is not valid", false)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("X-Vault-Token", token)
	}
	if c.B.Namespace != "" {
		req.Header.Set("X-Vault-Namespace", c.B.Namespace)
	}
	res, err := c.HTTP.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return c.fail(cancelled, false)
		}
		return c.fail("could not reach "+req.URL.Host, true)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if res.StatusCode >= 300 {
		var answer struct {
			Errors []string `json:"errors"`
		}
		_ = json.Unmarshal(raw, &answer)
		text := strings.ToLower(strings.Join(answer.Errors, "; "))
		switch {
		case res.StatusCode == 503 && strings.Contains(text, "sealed"):
			return &Error{Backend: c.B.Name, Sealed: true, Managed: c.B.Managed != ""}
		case res.StatusCode == 404:
			return c.fail("not found: "+path, false)
		case res.StatusCode == 403:
			return c.fail("permission denied for "+path, false)
		case res.StatusCode >= 500:
			return c.fail(fmt.Sprintf("answered HTTP %d", res.StatusCode), true)
		case len(answer.Errors) > 0:
			return c.fail(fmt.Sprintf("answered HTTP %d: %s", res.StatusCode, clip(strings.Join(answer.Errors, "; "))), false)
		}
		return c.fail(fmt.Sprintf("answered HTTP %d", res.StatusCode), false)
	}
	if out == nil || len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	if json.Unmarshal(raw, out) != nil {
		return c.fail("answered something that is not JSON", false)
	}
	return nil
}

func clip(s string) string {
	if len(s) > 200 {
		return s[:200] + "…"
	}
	return s
}

// Token is the token to send: the stored token, or an AppRole login's,
// cached until half its lease has passed.
func (c *Client) Token(ctx context.Context) (string, error) {
	if c.B.RoleID == "" {
		return c.B.Credential, nil
	}
	key := c.B.ID + ":" + fmt.Sprint(c.B.Version) + ":" + c.B.Address
	if v, ok := tokens.Load(key); ok && time.Now().Before(v.(cachedToken).until) {
		return v.(cachedToken).token, nil
	}
	var auth struct {
		Auth struct {
			ClientToken   string `json:"client_token"`
			LeaseDuration int    `json:"lease_duration"`
		} `json:"auth"`
	}
	if err := c.Do(ctx, "POST", "auth/approle/login", "", map[string]string{"role_id": c.B.RoleID, "secret_id": c.B.Credential}, &auth); err != nil {
		var e *Error
		if errors.As(err, &e) && !e.Sealed {
			e.Reason = "AppRole login failed: " + e.Reason
		}
		return "", err
	}
	if auth.Auth.ClientToken == "" {
		return "", c.fail("AppRole login returned no token", false)
	}
	lease := time.Duration(auth.Auth.LeaseDuration) * time.Second
	if lease <= 0 {
		lease = 10 * time.Minute
	}
	tokens.Store(key, cachedToken{auth.Auth.ClientToken, time.Now().Add(lease / 2)})
	return auth.Auth.ClientToken, nil
}

// Forget drops the cached token, after the backend refused it.
func (c *Client) Forget() {
	tokens.Delete(c.B.ID + ":" + fmt.Sprint(c.B.Version) + ":" + c.B.Address)
}

func escapePath(p string) string {
	parts := strings.Split(strings.Trim(p, "/"), "/")
	for i, s := range parts {
		parts[i] = url.PathEscape(s)
	}
	return strings.Join(parts, "/")
}

// Read reads a KV version 2 secret's data and metadata.
func (c *Client) Read(ctx context.Context, mount, path string) (map[string]any, Meta, error) {
	token, err := c.Token(ctx)
	if err != nil {
		return nil, Meta{}, err
	}
	var out struct {
		Data struct {
			Data     map[string]any `json:"data"`
			Metadata struct {
				Version     int       `json:"version"`
				CreatedTime time.Time `json:"created_time"`
			} `json:"metadata"`
		} `json:"data"`
	}
	if err := c.Do(ctx, "GET", url.PathEscape(mount)+"/data/"+escapePath(path), token, nil, &out); err != nil {
		var e *Error
		if errors.As(err, &e) && strings.HasPrefix(e.Reason, "not found") {
			e.Reason = "there is no secret " + mount + "/" + path
		}
		if errors.As(err, &e) && strings.HasPrefix(e.Reason, "permission denied") {
			c.Forget()
		}
		return nil, Meta{}, err
	}
	if out.Data.Data == nil {
		return nil, Meta{}, c.fail("there is no secret "+mount+"/"+path+" (it was deleted)", false)
	}
	return out.Data.Data, Meta{Version: out.Data.Metadata.Version, UpdatedAt: out.Data.Metadata.CreatedTime}, nil
}

// Value is one key of a read secret, as text (JSON for non-strings).
func Value(data map[string]any, key string) (string, bool) {
	v, ok := data[key]
	if !ok {
		return "", false
	}
	if s, ok := v.(string); ok {
		return s, true
	}
	b, _ := json.Marshal(v)
	return string(b), true
}

// Keys are a read secret's key names, sorted.
func Keys(data map[string]any) []string {
	out := []string{}
	for k := range data {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// List lists the names under a KV version 2 folder: secrets, and folders
// ending in /. A missing folder is empty.
func (c *Client) List(ctx context.Context, mount, path string) ([]string, error) {
	token, err := c.Token(ctx)
	if err != nil {
		return nil, err
	}
	p := url.PathEscape(mount) + "/metadata/"
	if path = strings.Trim(path, "/"); path != "" {
		p += escapePath(path) + "/"
	}
	var out struct {
		Data struct {
			Keys []string `json:"keys"`
		} `json:"data"`
	}
	if err := c.Do(ctx, "GET", p+"?list=true", token, nil, &out); err != nil {
		var e *Error
		if errors.As(err, &e) && strings.HasPrefix(e.Reason, "not found") {
			return []string{}, nil
		}
		return nil, err
	}
	if out.Data.Keys == nil {
		out.Data.Keys = []string{}
	}
	slices.Sort(out.Data.Keys)
	return out.Data.Keys, nil
}

// Create writes a new KV version 2 secret; it fails when the path already
// holds one (check-and-set 0), so it never overwrites.
func (c *Client) Create(ctx context.Context, mount, path string, data map[string]string) (Meta, error) {
	token, err := c.Token(ctx)
	if err != nil {
		return Meta{}, err
	}
	var out struct {
		Data struct {
			Version     int       `json:"version"`
			CreatedTime time.Time `json:"created_time"`
		} `json:"data"`
	}
	err = c.Do(ctx, "POST", url.PathEscape(mount)+"/data/"+escapePath(path), token, map[string]any{"data": data, "options": map[string]int{"cas": 0}}, &out)
	var e *Error
	if errors.As(err, &e) && strings.Contains(strings.ToLower(e.Reason), "check-and-set") {
		e.Reason = "a secret already exists at " + mount + "/" + path
	}
	return Meta{Version: out.Data.Version, UpdatedAt: out.Data.CreatedTime}, err
}
