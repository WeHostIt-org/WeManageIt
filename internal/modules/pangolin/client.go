package pangolin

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
	"strings"
	"time"

	"wemanageit/internal/sharedvalues"
)

// Client calls a Pangolin Integration API with a connection's key.
type Client struct {
	base, key string
	http      *http.Client
}

// APIError is an answer Pangolin gave other than success, with its message
// (never the key).
type APIError struct {
	Status  int
	Path    string
	Message string
}

func (e *APIError) Error() string {
	switch e.Status {
	case 401:
		return "Pangolin refused the API key; check it, and that the Integration API is enabled"
	case 403:
		return fmt.Sprintf("The API key may not use %s; give it that permission in Pangolin", e.Path)
	case 404:
		return fmt.Sprintf("Pangolin has no %s", e.Path)
	}
	if e.Message != "" {
		return fmt.Sprintf("Pangolin answered %d for %s: %s", e.Status, e.Path, e.Message)
	}
	return fmt.Sprintf("Pangolin answered %d for %s", e.Status, e.Path)
}

// Connect makes a client for a connection.
func (m *Module) Connect(ctx context.Context, id string) (*Client, Connection, error) {
	conn, err := m.Get(ctx, id)
	if err != nil {
		return nil, conn, err
	}
	var sealed, ca string
	if err = m.DB.QueryRow(ctx, `SELECT api_key,ca_pem FROM pangolin_connections WHERE id::text=$1`, id).Scan(&sealed, &ca); err != nil {
		return nil, conn, errors.New("Pangolin connection not found")
	}
	key := ""
	if conn.KeyValue != "" {
		values, err := sharedvalues.Resolve(ctx, m.DB, m.Vault, map[string]string{"KEY": conn.KeyValue})
		if err != nil || values["KEY"] == "" {
			return nil, conn, errors.New("Could not read the API key from shared value " + conn.KeyValue)
		}
		key = values["KEY"]
	} else if key, err = m.Vault.Open(sealed); err != nil {
		return nil, conn, errors.New("Could not decrypt the API key")
	}
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if ca != "" {
		pool := x509.NewCertPool()
		pool.AppendCertsFromPEM([]byte(ca))
		tlsConfig.RootCAs = pool
	}
	return &Client{base: conn.URL, key: key, http: &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{TLSClientConfig: tlsConfig, Proxy: http.ProxyFromEnvironment}}}, conn, nil
}

// Get reads a path below /v1 into out's data.
func (c *Client) Get(ctx context.Context, p string, out any) error {
	return c.Do(ctx, "GET", p, nil, out)
}

// Do calls the API. Pangolin answers {data, success, error, message,
// status}; out receives data.
func (c *Client) Do(ctx context.Context, method, p string, body, out any) error {
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+p, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.key)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return errors.New(c.redact("Could not reach Pangolin: " + err.Error()))
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 32<<20))
	var envelope struct {
		Data    json.RawMessage `json:"data"`
		Success bool            `json:"success"`
		Error   bool            `json:"error"`
		Message string          `json:"message"`
	}
	decoded := json.Unmarshal(raw, &envelope) == nil
	path, _, _ := strings.Cut(p, "?")
	if res.StatusCode < 200 || res.StatusCode > 299 || (decoded && envelope.Error) {
		message := ""
		if decoded {
			message = c.redact(envelope.Message)
		}
		if len(message) > 300 {
			message = message[:300]
		}
		return &APIError{Status: res.StatusCode, Path: path, Message: message}
	}
	if !decoded {
		return fmt.Errorf("Pangolin answered %s in a form WeManageIt does not read", path)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(envelope.Data, out); err != nil {
		return fmt.Errorf("Pangolin's answer for %s did not have the expected fields: %v", path, err)
	}
	return nil
}

// redact keeps the key out of messages that reach logs, the UI and audit.
func (c *Client) redact(s string) string {
	if c.key == "" {
		return s
	}
	return strings.ReplaceAll(s, c.key, "[redacted]")
}
