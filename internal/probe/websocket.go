package probe

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/coder/websocket"
)

func init() {
	Register("websocket-upgrade", checkWebSocket)
	RegisterValidator("websocket-upgrade", func(s *Spec) error {
		if err := httpNeedURL(s.URL, "ws", "wss"); err != nil {
			return err
		}
		return validateHTTPExtras(s)
	})
}

// checkWebSocket is up when the server upgrades the connection (101).
func checkWebSocket(ctx context.Context, s *Spec, env *Env) Result {
	client, tlsCfg, err := httpClient(s, env, false)
	if err != nil {
		return fail("%v", err)
	}
	defer client.CloseIdleConnections()
	header := http.Header{}
	header.Set("User-Agent", httpUserAgent)
	for k, v := range s.Headers {
		header.Set(k, v)
	}
	switch a := s.Auth; {
	case a == nil:
	case a.Method == "basic":
		r := &http.Request{Header: header}
		r.SetBasicAuth(a.Username, a.Password)
	case a.Method == "bearer":
		header.Set("Authorization", "Bearer "+a.Token)
	case a.Method == "oauth2-cc":
		tok, err := oauthToken(ctx, s, env)
		if err != nil {
			return fail("%v", err)
		}
		header.Set("Authorization", tok.Type()+" "+tok.AccessToken)
	}
	var resp *http.Response
	if s.WSIgnoreAcceptHeader {
		resp, err = wsHandshake(ctx, s, client, header)
	} else {
		var c *websocket.Conn
		opts := &websocket.DialOptions{HTTPClient: client, HTTPHeader: header}
		if s.WSSubprotocol != "" {
			opts.Subprotocols = []string{s.WSSubprotocol}
		}
		c, resp, err = websocket.Dial(ctx, s.URL, opts)
		if c != nil {
			c.CloseNow()
		}
	}
	var r Result
	if resp != nil {
		host := ""
		if resp.Request != nil {
			host = resp.Request.URL.Hostname()
		}
		r.Cert = certOf(resp.TLS, tlsCfg, host)
	}
	switch {
	case err != nil && resp != nil && resp.StatusCode != http.StatusSwitchingProtocols:
		r.Message = "HTTP " + httpStatusText(resp) + ", expected 101 Switching Protocols"
	case err != nil:
		r.Message = wsErrMessage(err)
	case s.WSSubprotocol != "" && resp.Header.Get("Sec-WebSocket-Protocol") != s.WSSubprotocol:
		r.Message = fmt.Sprintf("server did not accept subprotocol %q", s.WSSubprotocol)
	default:
		r.Up, r.Message = true, "101 Switching Protocols"
	}
	return r
}

func wsErrMessage(err error) string {
	msg := httpErrMessage(err)
	return strings.TrimPrefix(strings.TrimPrefix(msg, "failed to WebSocket dial: "), "failed to send handshake request: ")
}

// wsHandshake sends the upgrade request by hand and checks the response
// without verifying Sec-WebSocket-Accept.
func wsHandshake(ctx context.Context, s *Spec, client *http.Client, header http.Header) (*http.Response, error) {
	u, err := url.Parse(s.URL)
	if err != nil {
		return nil, err
	}
	switch strings.ToLower(u.Scheme) {
	case "ws":
		u.Scheme = "http"
	case "wss":
		u.Scheme = "https"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	for k, v := range header {
		req.Header[k] = v
	}
	if h := req.Header.Get("Host"); h != "" {
		req.Host = h
	}
	key := make([]byte, 16)
	_, _ = rand.Read(key)
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Sec-WebSocket-Version", "13")
	req.Header.Set("Sec-WebSocket-Key", base64.StdEncoding.EncodeToString(key))
	if s.WSSubprotocol != "" {
		req.Header.Set("Sec-WebSocket-Protocol", s.WSSubprotocol)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSwitchingProtocols {
		return resp, errors.New("not upgraded")
	}
	if !strings.EqualFold(resp.Header.Get("Upgrade"), "websocket") {
		return resp, fmt.Errorf("server upgraded to %q, not websocket", resp.Header.Get("Upgrade"))
	}
	return resp, nil
}
