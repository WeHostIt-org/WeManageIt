package flows

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/probe"
)

// Requests graph nodes make without a Credential (HTTP Request) leave
// through Core's probe guard, like the requests of incidents and plugins:
// every connection is checked against the address it actually dials,
// after name resolution. Cloud metadata addresses are always refused;
// private, loopback, link-local and carrier-grade NAT addresses are
// refused unless the host is one an instance administrator allowed in
// Flow settings. Requests with a Credential go through the Credentials
// service instead, which has the same rules plus its allowed hosts.

// Settings are the instance's Flow settings.
type Settings struct {
	// PrivateHosts are host names and addresses on private networks that
	// HTTP Request nodes may call without a Credential.
	PrivateHosts []string `json:"privateHosts"`
}

const maxPrivateHosts = 50

// settings reads the Flow settings; none saved is the defaults.
func (m *Module) settings(ctx context.Context) Settings {
	if m.testSettings != nil {
		return *m.testSettings
	}
	s := Settings{PrivateHosts: []string{}}
	var raw []byte
	if m.DB != nil && m.DB.QueryRow(ctx, `SELECT value FROM settings WHERE key='flows'`).Scan(&raw) == nil {
		_ = json.Unmarshal(raw, &s)
	}
	if s.PrivateHosts == nil {
		s.PrivateHosts = []string{}
	}
	return s
}

func (m *Module) getSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	platform.JSON(w, http.StatusOK, m.settings(r.Context()))
}

func (m *Module) putSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Settings
	if !platform.Decode(w, r, &in) {
		return
	}
	if len(in.PrivateHosts) > maxPrivateHosts {
		platform.Error(w, http.StatusBadRequest, "Allow at most 50 private hosts")
		return
	}
	hosts := []string{}
	for _, h := range in.PrivateHosts {
		h = strings.ToLower(strings.TrimSpace(h))
		if h == "" || len(h) > 253 || strings.ContainsAny(h, "/:@ ?#") {
			platform.Error(w, http.StatusBadRequest, "Private hosts are host names or addresses, without ports or paths")
			return
		}
		if !slices.Contains(hosts, h) {
			hosts = append(hosts, h)
		}
	}
	in.PrivateHosts = hosts
	raw, _ := json.Marshal(in)
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO settings(key,value) VALUES('flows',$1) ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value`, raw); err != nil {
		platform.Error(w, http.StatusInternalServerError, "Could not save the Flow settings")
		return
	}
	platform.Audit(m.DB, r, "flow.settings.update", "flows", "success")
	platform.JSON(w, http.StatusOK, in)
}

// errScheme refuses URLs other than http and https.
var errScheme = errors.New("only http and https URLs can be called")

// egressClient sends HTTP Request nodes' requests that carry no
// Credential, with the run's allowed private hosts.
func (m *Module) egressClient(ctx context.Context, timeout time.Duration) *http.Client {
	if m.testClient != nil {
		return m.testClient
	}
	allowed := map[string]bool{}
	for _, h := range m.settings(ctx).PrivateHosts {
		allowed[h] = true
	}
	transport := &http.Transport{
		Proxy:                 nil,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: timeout,
		MaxIdleConnsPerHost:   4,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, _, _ := net.SplitHostPort(address)
			return probe.GuardedDialer(allowed[strings.ToLower(strings.Trim(host, "[]"))], 15*time.Second).DialContext(ctx, network, address)
		},
	}
	return &http.Client{Timeout: timeout, Transport: transport, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("stopped after 5 redirects")
		}
		if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
			return errScheme
		}
		// The next host is checked when it is dialed; headers that carry
		// secrets are dropped by net/http when the host changes.
		return nil
	}}
}
