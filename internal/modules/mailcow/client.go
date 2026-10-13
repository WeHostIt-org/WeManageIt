package mailcow

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// Client calls a mailcow server's API (/api/v1) with an API key.
type Client struct {
	base, key string
	http      *http.Client
}

// NewClient makes a client for mailcow at address (https://host[:port]).
// connect, when set, is the host or host:port dialled instead of the
// address's host, such as a private-network IP; TLS still verifies the
// certificate for the address's own name.
func NewClient(address, key, connect string) *Client {
	transport := &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, ResponseHeaderTimeout: 60 * time.Second}
	if connect != "" {
		dialer := &net.Dialer{Timeout: 15 * time.Second}
		transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			_, port, _ := net.SplitHostPort(addr)
			target := connect
			if _, _, err := net.SplitHostPort(connect); err != nil {
				target = net.JoinHostPort(strings.Trim(connect, "[]"), port)
			}
			return dialer.DialContext(ctx, network, target)
		}
	}
	return &Client{base: strings.TrimRight(address, "/"), key: key, http: &http.Client{Timeout: 2 * time.Minute, Transport: transport}}
}

// Message is one entry of mailcow's answer to a change: type is success,
// info, warning, danger or error, and msg its text or a translation key
// with arguments.
type Message struct {
	Type string `json:"type"`
	Msg  any    `json:"msg"`
	Log  any    `json:"log,omitempty"`
}

// Text renders a message's msg for people.
func (m Message) Text() string {
	switch v := m.Msg.(type) {
	case string:
		return v
	case []any:
		parts := make([]string, 0, len(v))
		for _, p := range v {
			if b, err := json.Marshal(p); err == nil {
				parts = append(parts, strings.Trim(string(b), `"`))
			}
		}
		if len(parts) == 0 {
			return ""
		}
		if len(parts) == 1 {
			return parts[0]
		}
		return parts[0] + ": " + strings.Join(parts[1:], ", ")
	case nil:
		return ""
	}
	b, _ := json.Marshal(m.Msg)
	return string(b)
}

// APIError is an error mailcow answered with.
type APIError struct {
	Status   int
	Messages []Message
	Text     string
}

func (e *APIError) Error() string { return e.Text }

func isAccessDenied(err error) bool {
	var e *APIError
	return errors.As(err, &e) && (e.Status == 401 || e.Status == 403)
}

// ValidPath accepts an API path below /api/v1 such as get/mailbox/all.
func ValidPath(p string) bool {
	if p == "" || len(p) > 512 || strings.Contains(p, "..") || strings.HasPrefix(p, "/") {
		return false
	}
	action, _, _ := strings.Cut(p, "/")
	switch action {
	case "get", "add", "edit", "delete", "search":
	default:
		return false
	}
	for _, r := range p {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("/._-@+%:", r)) {
			return false
		}
	}
	return true
}

func (c *Client) do(ctx context.Context, method, p string, body any) (json.RawMessage, int, error) {
	if !ValidPath(p) {
		return nil, 0, fmt.Errorf("Invalid mailcow API path %q", p)
	}
	var input io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, 0, err
		}
		input = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+"/api/v1/"+p, input)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("X-API-Key", c.key)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err
		}
		return nil, 0, fmt.Errorf("Cannot reach mailcow: %v", err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if err != nil {
		return nil, res.StatusCode, fmt.Errorf("Could not read mailcow's answer: %v", err)
	}
	raw = bytes.TrimSpace(raw)
	msgs := messages(raw)
	switch {
	case res.StatusCode == 401 || (res.StatusCode == 403 && strings.Contains(strings.ToLower(joined(msgs)), "authentication")):
		return nil, 401, &APIError{Status: 401, Messages: msgs, Text: "mailcow refused the API key; check it and that this server's address is allowed to use the API"}
	case res.StatusCode == 403:
		return nil, 403, &APIError{Status: 403, Messages: msgs, Text: "mailcow refused the change: " + orStatus(joined(msgs), res.Status)}
	case res.StatusCode >= 300:
		return nil, res.StatusCode, &APIError{Status: res.StatusCode, Messages: msgs, Text: "mailcow answered " + orStatus(joined(msgs), res.Status)}
	case len(raw) > 0 && raw[0] == '<':
		return nil, res.StatusCode, &APIError{Status: 502, Text: "mailcow answered with a web page instead of the API; check the address"}
	case !json.Valid(raw) && len(raw) > 0:
		return nil, res.StatusCode, &APIError{Status: 502, Text: "mailcow answered in a form WeManageIt does not read"}
	}
	return raw, res.StatusCode, nil
}

func orStatus(s, status string) string {
	if s == "" {
		return status
	}
	return s
}

// messages reads mailcow's change answers: one message or a list of them.
// Anything else (an object or list of records) has none.
func messages(raw json.RawMessage) []Message {
	var one Message
	if json.Unmarshal(raw, &one) == nil && one.Type != "" {
		return []Message{one}
	}
	var list []Message
	if json.Unmarshal(raw, &list) == nil {
		out := list[:0]
		for _, m := range list {
			if m.Type != "" {
				out = append(out, m)
			}
		}
		return out
	}
	return nil
}

func joined(msgs []Message) string {
	parts := []string{}
	for _, m := range msgs {
		if t := m.Text(); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, "; ")
}

func failed(msgs []Message) []Message {
	out := []Message{}
	for _, m := range msgs {
		if m.Type == "danger" || m.Type == "error" {
			out = append(out, m)
		}
	}
	return out
}

// Get reads an API path into out. A get that mailcow answers with an error
// message (such as an unknown object) is an error.
func (c *Client) Get(ctx context.Context, p string, out any) error {
	raw, err := c.GetRaw(ctx, p)
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		// mailcow answers an empty list with {}.
		if string(raw) == "{}" || string(raw) == "" || string(raw) == "null" {
			return nil
		}
		return fmt.Errorf("mailcow answered %s in a form WeManageIt does not read", p)
	}
	return nil
}

// GetRaw reads an API path as mailcow answers it.
func (c *Client) GetRaw(ctx context.Context, p string) (json.RawMessage, error) {
	raw, status, err := c.do(ctx, "GET", p, nil)
	if err != nil {
		return nil, err
	}
	if bad := failed(messages(raw)); len(bad) > 0 {
		return nil, &APIError{Status: status, Messages: bad, Text: "mailcow: " + joined(bad)}
	}
	if len(raw) == 0 {
		raw = json.RawMessage("null")
	}
	return raw, nil
}

// Post changes something (add, edit or delete) and returns mailcow's
// messages. Any danger or error message fails the change: mailcow answers
// HTTP 200 either way.
func (c *Client) Post(ctx context.Context, p string, body any) ([]Message, error) {
	raw, status, err := c.do(ctx, "POST", p, body)
	if err != nil {
		return nil, err
	}
	msgs := messages(raw)
	if bad := failed(msgs); len(bad) > 0 {
		return msgs, &APIError{Status: status, Messages: msgs, Text: "mailcow: " + joined(bad)}
	}
	if msgs == nil {
		msgs = []Message{}
	}
	return msgs, nil
}

// List reads an API path that answers with records, accepting mailcow's
// shapes: a list, {} for none, a single record, or records keyed by name
// (whose key becomes the record's "name" when it has none).
func (c *Client) List(ctx context.Context, p string) ([]map[string]any, error) {
	raw, err := c.GetRaw(ctx, p)
	if err != nil {
		return nil, err
	}
	return records(raw), nil
}

func records(raw json.RawMessage) []map[string]any {
	var list []map[string]any
	if json.Unmarshal(raw, &list) == nil {
		if list == nil {
			list = []map[string]any{}
		}
		return list
	}
	var values []any
	if json.Unmarshal(raw, &values) == nil {
		out := make([]map[string]any, 0, len(values))
		for _, v := range values {
			out = append(out, map[string]any{"value": v})
		}
		return out
	}
	var obj map[string]any
	if json.Unmarshal(raw, &obj) != nil || len(obj) == 0 {
		return []map[string]any{}
	}
	keyed := true
	for _, v := range obj {
		if _, ok := v.(map[string]any); !ok {
			keyed = false
			break
		}
	}
	if !keyed {
		return []map[string]any{obj}
	}
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]map[string]any, 0, len(obj))
	for _, k := range keys {
		rec := obj[k].(map[string]any)
		if _, ok := rec["name"]; !ok {
			rec["name"] = k
		}
		out = append(out, rec)
	}
	return out
}
