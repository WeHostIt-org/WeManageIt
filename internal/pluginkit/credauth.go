package pluginkit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Credential auth (plugin API 7): how Core adds a plugin credential type's
// auth entries to a request. Core (connresources) and wmi plugin node both
// call ApplyCredential, so a plugin's local test sends what Core sends.
// Entries apply in order.

// Held is what Core keeps for a credential between requests: the token a
// token-exchange entry signed in for.
type Held struct {
	Token string
	// Now is when signatures are made (time.Now when zero).
	Now time.Time
}

// ApplyCredential adds a credential's auth entries to req. values are the
// credential's fields, resolved.
func ApplyCredential(req *http.Request, auths []Auth, values map[string]string, held Held) error {
	x := func(s string) string { return Expand(s, values) }
	for _, a := range auths {
		switch a.Type {
		case "bearer":
			req.Header.Set("Authorization", "Bearer "+x(a.Token))
		case "header":
			req.Header.Set(a.Name, x(a.Value))
		case "basic":
			req.SetBasicAuth(x(a.Username), x(a.Password))
		case "query":
			q := req.URL.Query()
			q.Set(a.Name, x(a.Value))
			req.URL.RawQuery = q.Encode()
		case "body":
			if err := setBodyField(req, a.Name, x(a.Value)); err != nil {
				return err
			}
		case "token-exchange":
			if held.Token == "" {
				return errors.New("the credential has not signed in")
			}
			sendHeld(req, a, held.Token, true)
		case "hmac", "jwt", "aws-sigv4", "azure-shared-key", "snowflake-jwt":
			now := held.Now
			if now.IsZero() {
				now = time.Now()
			}
			if err := sign(req, a, values, now); err != nil {
				return err
			}
		default:
			return fmt.Errorf("%s is not a way to send a credential", a.Type)
		}
	}
	return nil
}

// ReadBody reads a request's body and puts it back, so it can be read
// again (by a retry, or a signature over it).
func ReadBody(req *http.Request) ([]byte, error) {
	if req.Body == nil || req.Body == http.NoBody {
		return nil, nil
	}
	b, err := io.ReadAll(io.LimitReader(req.Body, 64<<20))
	req.Body.Close()
	if err != nil {
		return nil, errors.New("could not read the request's body")
	}
	SetBody(req, b)
	return b, nil
}

// SetBody replaces a request's body.
func SetBody(req *http.Request, b []byte) {
	req.Body = io.NopCloser(bytes.NewReader(b))
	req.ContentLength = int64(len(b))
	req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(b)), nil }
	if len(b) == 0 {
		req.Body = http.NoBody
	}
}

// setBodyField adds a field to a form or JSON object body; a request
// without a body gets a form body holding the field.
func setBodyField(req *http.Request, name, value string) error {
	body, err := ReadBody(req)
	if err != nil {
		return err
	}
	media, _, _ := mime.ParseMediaType(req.Header.Get("Content-Type"))
	switch {
	case len(bytes.TrimSpace(body)) == 0 && (media == "" || media == "application/x-www-form-urlencoded"):
		if req.Method == "GET" || req.Method == "HEAD" {
			return fmt.Errorf("the credential goes in the body, and a %s request has none", req.Method)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		SetBody(req, []byte(url.Values{name: {value}}.Encode()))
	case media == "application/x-www-form-urlencoded":
		form, err := url.ParseQuery(string(body))
		if err != nil {
			return errors.New("the request's form body could not be read")
		}
		form.Set(name, value)
		SetBody(req, []byte(form.Encode()))
	case media == "application/json" || strings.HasSuffix(media, "+json"):
		obj := map[string]any{}
		if len(bytes.TrimSpace(body)) > 0 {
			d := json.NewDecoder(bytes.NewReader(body))
			d.UseNumber()
			if d.Decode(&obj) != nil {
				return errors.New("the credential goes in the body, which must then be a JSON object")
			}
		}
		obj[name] = value
		b, _ := json.Marshal(obj)
		SetBody(req, b)
	default:
		return fmt.Errorf("the credential goes in the body, which must be a form or a JSON object, not %s", strconv.Quote(media))
	}
	return nil
}

// TokenExchange signs in for a short-lived token (token-exchange): Core
// sends the request URL names (with Body, Headers and Basic credentials
// from Username and Password, all templates over the credential's
// fields), reads the token at Token (a path into the JSON answer, such as
// response.token), keeps it for ExpiresIn (a path to seconds) or TTL,
// whichever is shorter, and signs in again on expiry or a 401.
type TokenExchange struct {
	URL      string            `json:"url"`
	Method   string            `json:"method,omitempty"`
	BodyType string            `json:"bodyType,omitempty"`
	Body     map[string]string `json:"body,omitempty"`
	Headers  map[string]string `json:"headers,omitempty"`
	Username string            `json:"username,omitempty"`
	Password string            `json:"password,omitempty"`
	Token    string            `json:"token"`
	// ExpiresIn is a path to the token's lifetime in seconds; TTL (a Go
	// duration, 1m to 24h, 1h by default) bounds it.
	ExpiresIn string `json:"expiresIn,omitempty"`
	TTL       string `json:"ttl,omitempty"`
}

// Request is the sign-in request for a credential's values.
func (x *TokenExchange) Request(ctx context.Context, values map[string]string) (*http.Request, error) {
	e := func(s string) string { return Expand(s, values) }
	method := strings.ToUpper(x.Method)
	if method == "" {
		method = "POST"
	}
	var body io.Reader
	contentType := ""
	if method != "GET" {
		switch x.BodyType {
		case "form":
			form := url.Values{}
			for k, v := range x.Body {
				form.Set(k, e(v))
			}
			body, contentType = strings.NewReader(form.Encode()), "application/x-www-form-urlencoded"
		default:
			obj := map[string]string{}
			for k, v := range x.Body {
				obj[k] = e(v)
			}
			b, _ := json.Marshal(obj)
			body, contentType = bytes.NewReader(b), "application/json"
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, e(x.URL), body)
	if err != nil || req.URL.Host == "" {
		return nil, errors.New("the credential's sign-in address is not valid")
	}
	for k, v := range x.Headers {
		req.Header.Set(k, e(v))
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set("Accept", "application/json")
	if x.Username != "" || x.Password != "" {
		req.SetBasicAuth(e(x.Username), e(x.Password))
	}
	return req, nil
}

// Answer reads the token and how long to keep it from the sign-in's
// answer. Errors never quote the answer, which may hold secrets.
func (x *TokenExchange) Answer(status int, body []byte) (string, time.Duration, error) {
	if status < 200 || status > 299 {
		return "", 0, fmt.Errorf("signing in failed (HTTP %d)", status)
	}
	var v any
	d := json.NewDecoder(bytes.NewReader(body))
	d.UseNumber()
	if d.Decode(&v) != nil {
		return "", 0, errors.New("signing in answered with something other than JSON")
	}
	token, _ := lookup(v, x.Token).(string)
	if token == "" {
		return "", 0, fmt.Errorf("signing in answered without a token at %s", x.Token)
	}
	ttl := time.Hour
	if t, err := time.ParseDuration(x.TTL); err == nil {
		ttl = t
	}
	if x.ExpiresIn != "" {
		if n, err := strconv.ParseFloat(fmt.Sprint(lookup(v, x.ExpiresIn)), 64); err == nil && n > 0 {
			if left := time.Duration(n)*time.Second - time.Minute; left < ttl {
				ttl = left
			}
		}
	}
	return token, max(ttl, time.Minute), nil
}

// lookup follows a dot path (a.b.0.c) into decoded JSON.
func lookup(v any, path string) any {
	for _, part := range strings.Split(path, ".") {
		switch t := v.(type) {
		case map[string]any:
			v = t[part]
		case []any:
			i, err := strconv.Atoi(part)
			if err != nil || i < 0 || i >= len(t) {
				return nil
			}
			v = t[i]
		default:
			return nil
		}
	}
	if n, ok := v.(json.Number); ok {
		return n.String()
	}
	return v
}

// Exchanges says whether a credential's auth signs in for a token.
func Exchanges(auths []Auth) bool {
	for _, a := range auths {
		if a.Type == "token-exchange" {
			return true
		}
	}
	return false
}

// sendHeld puts an exchanged token or a signature where an entry says:
// in a header (Authorization by default) or a query parameter, after
// Prefix ("Bearer " by default for a token in Authorization).
func sendHeld(req *http.Request, a Auth, value string, bearer bool) {
	name, prefix := a.Name, ""
	if name == "" {
		name = "Authorization"
	}
	if a.Prefix != nil {
		prefix = *a.Prefix
	} else if bearer && a.In != "query" && strings.EqualFold(name, "Authorization") {
		prefix = "Bearer "
	}
	if a.In == "query" {
		q := req.URL.Query()
		q.Set(name, prefix+value)
		req.URL.RawQuery = q.Encode()
		return
	}
	req.Header.Set(name, prefix+value)
}
