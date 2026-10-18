package probe

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
)

func init() {
	Register("rabbitmq", checkRabbitMQ)
	RegisterValidator("rabbitmq", func(s *Spec) error {
		if s.RabbitMQ == nil || len(s.RabbitMQ.Nodes) == 0 {
			return errors.New("at least one node is required")
		}
		for _, n := range s.RabbitMQ.Nodes {
			u, err := url.Parse(strings.TrimSpace(n))
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return fmt.Errorf("node %q is not an http(s) management API URL", n)
			}
		}
		return nil
	})
}

// checkRabbitMQ asks each node's management API for alarms; the first
// healthy node makes the check pass.
func checkRabbitMQ(ctx context.Context, s *Spec, env *Env) Result {
	rq := s.RabbitMQ
	if rq == nil || len(rq.Nodes) == 0 {
		return fail("no RabbitMQ nodes")
	}
	var cert *Cert
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
			return env.dial(ctx, s.network("tcp"), addr)
		},
		DisableKeepAlives: true,
		Proxy:             nil,
	}
	tr.DialTLSContext = func(ctx context.Context, _, addr string) (net.Conn, error) {
		host, _, _ := net.SplitHostPort(addr)
		cfg, err := s.tlsConfig(env, host)
		if err != nil {
			return nil, err
		}
		conn, err := env.dial(ctx, s.network("tcp"), addr)
		if err != nil {
			return nil, err
		}
		tc := tls.Client(conn, cfg)
		if err := tc.HandshakeContext(ctx); err != nil {
			conn.Close()
			return nil, err
		}
		cs := tc.ConnectionState()
		cert = certOf(&cs, cfg, host)
		return tc, nil
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	var problems []string
	for _, node := range rq.Nodes {
		name, msg, healthy := rabbitNode(ctx, client, rq, node)
		if healthy {
			r := ok("%s: %s", name, msg)
			r.Cert = cert
			return r
		}
		problems = append(problems, name+": "+msg)
		if ctx.Err() != nil {
			break
		}
	}
	return Result{Message: strings.Join(problems, "; "), Cert: cert}
}

// rabbitNode checks one node; name is its URL without credentials.
func rabbitNode(ctx context.Context, client *http.Client, rq *RabbitMQ, node string) (name, msg string, healthy bool) {
	u, err := url.Parse(strings.TrimSpace(node))
	if err != nil || u.Host == "" {
		return "node", "not a URL", false
	}
	user, pass := rq.Username, rq.Password
	if u.User != nil {
		if user == "" {
			user = u.User.Username()
		}
		if p, set := u.User.Password(); set && pass == "" {
			pass = p
		}
		u.User = nil
	}
	name = u.Scheme + "://" + u.Host
	u.Path = strings.TrimSuffix(u.Path, "/") + "/api/health/checks/alarms/"
	u.RawQuery, u.Fragment = "", ""
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return name, err.Error(), false
	}
	req.SetBasicAuth(user, pass)
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return name, redactSecrets(err.Error(), pass), false
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	var res struct {
		Status string `json:"status"`
		Reason string `json:"reason"`
		Error  string `json:"error"`
	}
	_ = json.Unmarshal(body, &res)
	switch {
	case resp.StatusCode == http.StatusOK && res.Status == "ok":
		return name, "OK", true
	case resp.StatusCode == http.StatusUnauthorized:
		return name, "HTTP 401: wrong username or password", false
	case res.Reason != "":
		return name, fmt.Sprintf("HTTP %d: %s", resp.StatusCode, res.Reason), false
	case res.Error != "":
		return name, fmt.Sprintf("HTTP %d: %s", resp.StatusCode, res.Error), false
	}
	return name, fmt.Sprintf("HTTP %s", resp.Status), false
}
