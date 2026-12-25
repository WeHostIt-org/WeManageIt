package secrets

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"wemanageit/internal/probe"
)

// throughAPI sets a generated value at its other end with one HTTPS request,
// such as the signing secret of a webhook at whoever sends it. The value
// leaves Core for the address in the policy, which an approver sees.
//
// The Credential only gives the Authorization header, and only when its own
// address is on the same host: whoever may edit it cannot turn the value
// elsewhere, and whoever writes the policy cannot turn the header elsewhere.
type throughAPI struct {
	// roots replace the system's certificate authorities in tests only.
	roots *x509.CertPool
}

func (throughAPI) Info() RotatorInfo {
	return RotatorInfo{ID: "https", Label: "Generated Value, Set Through an API", Description: "Makes a random value and sends it over HTTPS to whoever has to know it, such as the sender of a webhook.",
		Fields: []RotatorField{
			{Key: "url", Label: "Address", Hint: "Starts with https://. The new value is sent there.", Required: true},
			{Key: "method", Label: "Method", Hint: "PATCH, PUT or POST. PATCH when empty."},
			{Key: "field", Label: "JSON Field for the Value", Hint: "Such as secret, or config.secret for a field inside another.", Required: true},
			{Key: "body", Label: "Other JSON Fields", Hint: `A JSON object sent with it, such as {"active":true}.`},
			{Key: "connection", Label: "Credential", Hint: "An HTTP API Credential in the default workspace for the same host, if the address needs a sign-in."},
			lengthField}}
}

func (throughAPI) address(c map[string]string) (*url.URL, error) {
	u, err := url.Parse(c["url"])
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return nil, errors.New("Address is one that starts with https://, without a sign-in in it")
	}
	return u, nil
}

func method(c map[string]string) string {
	if c["method"] == "" {
		return http.MethodPatch
	}
	return strings.ToUpper(c["method"])
}

func (x throughAPI) Validate(c map[string]string) error {
	if _, err := x.address(c); err != nil {
		return err
	}
	if m := method(c); m != http.MethodPatch && m != http.MethodPut && m != http.MethodPost {
		return errors.New("Method is PATCH, PUT or POST")
	}
	if _, err := x.body(c, "x"); err != nil {
		return err
	}
	_, err := length(c)
	return err
}

// body is the JSON object with value at the field's path.
func (throughAPI) body(c map[string]string, value string) ([]byte, error) {
	out := map[string]any{}
	if s := strings.TrimSpace(c["body"]); s != "" && (json.Unmarshal([]byte(s), &out) != nil || out == nil) {
		return nil, errors.New("Other JSON Fields is a JSON object")
	}
	at, path := out, strings.Split(c["field"], ".")
	for i, k := range path {
		if k == "" || len(path) > 8 {
			return nil, errors.New("JSON Field for the Value is a name, or names with a dot between them")
		}
		if i == len(path)-1 {
			at[k] = value
			break
		}
		next, ok := at[k].(map[string]any)
		if _, there := at[k]; there && !ok {
			return nil, errors.New("JSON Field for the Value goes through a field that is no object")
		} else if !there {
			next = map[string]any{}
			at[k] = next
		}
		at = next
	}
	return json.Marshal(out)
}

func (throughAPI) Generate(c map[string]string, old string) (string, error) {
	return generated{}.Generate(c, old)
}

func (x throughAPI) tls() *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: x.roots}
}

// authorization opens the Credential's header.
func (x throughAPI) authorization(ctx context.Context, t Target, u *url.URL) (string, error) {
	if t.Config["connection"] == "" {
		return "", nil
	}
	if t.SignIn == nil {
		return "", errors.New("the Credential could not be opened")
	}
	base, header, err := t.SignIn(ctx, t.Config["connection"])
	if err != nil {
		return "", errors.New("the Credential could not be opened")
	}
	if b, err := url.Parse(base); err != nil || b.Scheme != "https" || !strings.EqualFold(b.Host, u.Host) {
		return "", errors.New("the Credential is for another host than the address")
	}
	return header, nil
}

// Current sends nothing: it opens the Credential and checks the server's
// certificate, so that a rotation fails before anything changed.
func (x throughAPI) Current(ctx context.Context, t Target) error {
	u, err := x.address(t.Config)
	if err != nil {
		return err
	}
	if _, err = x.authorization(ctx, t, u); err != nil {
		return err
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	conn, err := probe.GuardedDialer(true, 15*time.Second).DialContext(ctx, "tcp", net.JoinHostPort(u.Hostname(), port))
	if err != nil {
		return errors.New("the address did not answer")
	}
	defer conn.Close()
	config := x.tls()
	config.ServerName = u.Hostname()
	if tls.Client(conn, config).HandshakeContext(ctx) != nil {
		return errors.New("the address has no certificate Core can verify")
	}
	return nil
}

// send sets value there. What the server answers is not passed on: it can
// repeat the value.
func (x throughAPI) send(ctx context.Context, t Target, value string) error {
	u, err := x.address(t.Config)
	if err != nil {
		return err
	}
	header, err := x.authorization(ctx, t, u)
	if err != nil {
		return err
	}
	body, err := x.body(t.Config, passwordOf(value))
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, method(t.Config), u.String(), bytes.NewReader(body))
	if err != nil {
		return errors.New("the address is not valid")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if header != "" {
		req.Header.Set("Authorization", header)
	}
	client := &http.Client{Timeout: 30 * time.Second,
		Transport:     &http.Transport{DialContext: probe.GuardedDialer(true, 15*time.Second).DialContext, TLSClientConfig: x.tls(), TLSHandshakeTimeout: 10 * time.Second, DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return errors.New("the address did not answer, or has no certificate Core can verify")
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return fmt.Errorf("the address answered HTTP %d", res.StatusCode)
	}
	return nil
}

func (x throughAPI) Apply(ctx context.Context, t Target) error  { return x.send(ctx, t, t.New) }
func (x throughAPI) Revert(ctx context.Context, t Target) error { return x.send(ctx, t, t.Old) }

// Verify and Revoke have nothing to do: an API does not show a secret, and
// the new one took the old one's place.
func (throughAPI) Verify(context.Context, Target) error { return nil }
func (throughAPI) Revoke(context.Context, Target) error { return nil }
