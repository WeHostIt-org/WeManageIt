package connresources

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"time"

	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
	"wemanageit/internal/probe"
)

// Module is the credentials.Service the graph engine calls.
var _ credentials.Service = (*Module)(nil)

// egressClient sends requests that carry a Credential: through the probe
// guard (metadata addresses never; private networks only for Credentials
// an instance administrator saved), without a proxy, and following
// redirects only on the same scheme and host, so a secret stays with the
// hosts it was meant for.
func (m *Module) egressClient(allowPrivate bool) *http.Client {
	if m.EgressClient != nil {
		return m.EgressClient(allowPrivate)
	}
	return &http.Client{
		Timeout: 2 * time.Minute,
		Transport: &http.Transport{
			Proxy:                 nil,
			DialContext:           probe.GuardedDialer(allowPrivate, 15*time.Second).DialContext,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: 90 * time.Second,
			MaxIdleConnsPerHost:   4,
		},
		CheckRedirect: sameHostRedirect,
	}
}

// privateOnlyClient is the egress client for calls that must stay on the
// private network (credentials.PrivateOnly).
func privateOnlyClient() *http.Client {
	return &http.Client{
		Timeout: 2 * time.Minute,
		Transport: &http.Transport{
			Proxy:                 nil,
			DialContext:           probe.PrivateOnlyDialer(15 * time.Second).DialContext,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: 90 * time.Second,
		},
		CheckRedirect: sameHostRedirect,
	}
}

func sameHostRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return errors.New("stopped after 5 redirects")
	}
	if req.URL.Scheme != via[0].URL.Scheme || req.URL.Host != via[0].URL.Host {
		return http.ErrUseLastResponse
	}
	return nil
}

// tally counts a node run's requests until Done audits them.
type tally struct {
	requests, failures int
	hosts              []string
	started            time.Time
}

type tallies struct {
	mu   sync.Mutex
	runs map[string]*tally
}

func useKey(u credentials.Use) string {
	return u.Job + "\x00" + u.Flow + "\x00" + u.Node + "\x00" + u.Credential
}

func (m *Module) count(use credentials.Use, host string, failed bool) {
	m.uses.mu.Lock()
	defer m.uses.mu.Unlock()
	if m.uses.runs == nil {
		m.uses.runs = map[string]*tally{}
	}
	// Runs that never called Done are dropped after a day.
	if len(m.uses.runs) > 1000 {
		for k, t := range m.uses.runs {
			if time.Since(t.started) > 24*time.Hour {
				delete(m.uses.runs, k)
			}
		}
	}
	t := m.uses.runs[useKey(use)]
	if t == nil {
		t = &tally{started: time.Now()}
		m.uses.runs[useKey(use)] = t
	}
	t.requests++
	if failed {
		t.failures++
	}
	if host != "" && !slices.Contains(t.hosts, host) && len(t.hosts) < 20 {
		t.hosts = append(t.hosts, host)
	}
}

// refuse audits a use that was not allowed, at once.
func (m *Module) refuse(ctx context.Context, use credentials.Use, u platform.User, host string, err error) error {
	if u.ID == "" {
		u = platform.User{ID: use.UserID, Username: use.UserID}
	}
	m.audit(ctx, u, "credential.use", use.Credential, "denied", map[string]any{"flow": use.Flow, "node": use.Node, "job": use.Job, "host": host, "reason": err.Error()})
	return err
}

// Do adds a Credential to a request and sends it (credentials.Service).
func (m *Module) Do(ctx context.Context, use credentials.Use, req *http.Request) (*http.Response, error) {
	s, u, err := m.openCredential(ctx, use)
	if err != nil {
		return nil, m.refuse(ctx, use, u, "", err)
	}
	if req == nil || req.URL == nil {
		return nil, errors.New("no request to send")
	}
	host := hostOnly(req.URL)
	if slices.Contains(SigningCredentialTypes, s.Type) {
		return nil, m.refuse(ctx, use, u, host, fmt.Errorf("Credential %s is a signing key for the JWT and TOTP nodes; Core never sends it in a request", s.Name))
	}
	if s.Type == RunnerCredentialType {
		return nil, m.refuse(ctx, use, u, host, fmt.Errorf("Credential %s holds variables for infrastructure plans; Core never sends it in a request", s.Name))
	}
	if credentials.IsAIType(s.Type) && use.Purpose != credentials.PurposeAIModel {
		return nil, m.refuse(ctx, use, u, host, credentials.AIRefusal(s.Name))
	}
	if use.Purpose == credentials.PurposeAIModel {
		// Core sends it, to the provider the Credential names; the Flow
		// around the call never sees it.
		ctx = connection(ctx, s)
	}
	v, _, err := m.resolve(ctx, use.Workspace, u, use.Job, s.Name, nil)
	if err != nil {
		return nil, m.refuse(ctx, use, u, host, err)
	}
	var adminSaved bool
	_ = m.DB.QueryRow(ctx, `SELECT admin_saved FROM credential_state WHERE resource_id::text=$1`, s.ID).Scan(&adminSaved)
	hosts, err := ParseHosts(text(v, "allowedHosts"))
	switch {
	case err != nil:
		return nil, m.refuse(ctx, use, u, host, fmt.Errorf("Credential %s has no usable allowed hosts: %w", s.Name, err))
	case req.URL.User != nil:
		return nil, m.refuse(ctx, use, u, host, errors.New("Put credentials in a Credential, not in the address"))
	case req.URL.Scheme != "https" && !(adminSaved && req.URL.Scheme == "http"):
		return nil, m.refuse(ctx, use, u, host, fmt.Errorf("Credential %s is sent over https only", s.Name))
	case !HostAllowed(hosts, req.URL):
		return nil, m.refuse(ctx, use, u, host, fmt.Errorf("Credential %s may not be sent to %s; add the host to its allowed hosts", s.Name, req.URL.Host))
	}
	t, err := m.typeOf(ctx, s.WorkspaceID, s.Type)
	if err != nil {
		return nil, err
	}
	secrets := []string{}
	for _, k := range SecretFields(t.Schema) {
		if str, ok := v[k].(string); ok {
			secrets = append(secrets, str)
		}
	}
	retry := req.Body == nil || req.Body == http.NoBody || req.GetBody != nil
	send := func(stale string) (*http.Response, string, error) {
		out := req.Clone(ctx)
		if req.GetBody != nil {
			body, err := req.GetBody()
			if err != nil {
				return nil, "", err
			}
			out.Body = body
		}
		access, err := m.apply(ctx, out, s, v, u, use.Job, stale, adminSaved)
		if err != nil {
			return nil, access, err
		}
		client := m.egressClient(adminSaved)
		if credentials.PrivateOnly(ctx) {
			// The AI policy allowed this call as a local one: it may reach
			// private addresses only, whatever the name resolves to now.
			client = privateOnlyClient()
		}
		res, err := client.Do(out)
		return res, access, err
	}
	res, access, err := send("")
	if err == nil && res.StatusCode == http.StatusUnauthorized && (credentialKind(s.Type) == "oauth2" || exchanges(s.Type)) && retry {
		// One fresh token and one more try.
		res.Body.Close()
		res, access, err = send(access)
	}
	m.count(use, host, err != nil)
	if err != nil {
		return nil, scrubErr(err, append(secrets, access)...)
	}
	// The request that was sent carries the secret: give back the node's.
	res.Request = req
	return res, nil
}

// apply adds a Credential's values to a request; for OAuth2 it returns
// the access token used.
func (m *Module) apply(ctx context.Context, req *http.Request, s stored, v map[string]any, u platform.User, job, stale string, adminSaved bool) (string, error) {
	switch credentialKind(s.Type) {
	case "api_key":
		name, key := text(v, "name"), fmt.Sprint(v["key"])
		if text(v, "in") == "query" {
			q := req.URL.Query()
			q.Set(name, key)
			req.URL.RawQuery = q.Encode()
		} else {
			req.Header.Set(name, key)
		}
	case "header_auth":
		headers, err := ParseHeaders(fmt.Sprint(v["headers"]))
		if err != nil {
			return "", fmt.Errorf("Credential %s: %w", s.Name, err)
		}
		for _, h := range headers {
			req.Header.Set(h[0], h[1])
		}
	case "basic_auth":
		req.SetBasicAuth(text(v, "user"), fmt.Sprint(v["password"]))
	case "bearer_token":
		req.Header.Set("Authorization", "Bearer "+fmt.Sprint(v["token"]))
	case "ai_anthropic":
		req.Header.Set("X-Api-Key", fmt.Sprint(v["apiKey"]))
	case "ai_gemini":
		req.Header.Set("X-Goog-Api-Key", fmt.Sprint(v["apiKey"]))
	case "ai_openai", "ai_xai", "ai_deepseek", "ai_mistral", "ai_ollama", "ai_voyage", "ai_openai_compatible":
		if key := text(v, "apiKey"); key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
	case "plugin":
		t, _ := pluginType(s.Type)
		var held pluginkit.Held
		if exchangeEntry(t) != nil {
			token, err := m.exchangeToken(ctx, s, t, v, u, job, stale, adminSaved)
			if err != nil {
				return "", err
			}
			if m.Jobs != nil {
				m.Jobs.Mask(ctx, job, token)
			}
			held.Token = token
		}
		if err := applyPlugin(t, req, v, held); err != nil {
			return held.Token, fmt.Errorf("Credential %s: %w", s.Name, err)
		}
		return held.Token, nil
	case "oauth2":
		access, err := m.token(ctx, s, v, u, job, stale, adminSaved)
		if err != nil {
			return "", err
		}
		if m.Jobs != nil {
			m.Jobs.Mask(ctx, job, access)
		}
		name, prefix := text(v, "tokenHeader"), text(v, "tokenPrefix")
		switch {
		case name == "" && prefix == "":
			name, prefix = "Authorization", "Bearer "
		case name == "":
			name, prefix = "Authorization", prefix+" "
		case prefix != "":
			prefix += " "
		}
		req.Header.Set(name, prefix+access)
		return access, nil
	case "jwt_key", "totp":
		return "", fmt.Errorf("Credential %s is a signing key for the JWT and TOTP nodes; Core never sends it in a request", s.Name)
	default:
		return "", fmt.Errorf("%s is not a credential type", s.Type)
	}
	return "", nil
}

// Done audits a node run's use of a Credential (credentials.Service).
func (m *Module) Done(ctx context.Context, use credentials.Use, runErr error) {
	m.uses.mu.Lock()
	t := m.uses.runs[useKey(use)]
	delete(m.uses.runs, useKey(use))
	m.uses.mu.Unlock()
	if t == nil {
		return
	}
	u, err := m.user(ctx, use.UserID)
	if err != nil {
		u = platform.User{ID: use.UserID, Username: use.UserID}
	}
	outcome := "success"
	if runErr != nil || t.failures > 0 {
		outcome = "failure"
	}
	details := map[string]any{"flow": use.Flow, "node": use.Node, "job": use.Job, "requests": t.requests, "failures": t.failures, "hosts": t.hosts}
	m.audit(ctx, u, "credential.use", use.Credential, outcome, details)
	in := use.Flow
	if use.Node != "" {
		in += "/" + use.Node
	}
	if _, err = m.DB.Exec(ctx, `UPDATE credential_state SET uses=uses+$2,last_used_at=now(),last_used_in=$3 WHERE resource_id::text=$1`, use.Credential, t.requests, in); err == nil {
		_ = live.Publish(ctx, m.DB, "/credentials/"+use.Credential)
	}
}
