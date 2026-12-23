package agents

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/netguard"
	"wemanageit/internal/platform"
)

// Agent Trust (Settings → HTTPS): which authorities agents trust for Core's
// HTTPS certificate. Agents that pin Core's private authority refuse any
// other certificate, publicly trusted or not, so moving Core to a publicly
// trusted certificate (behind a proxy, or from Let's Encrypt) needs them to
// trust the system's authorities first. Core sends the mode in its trust
// answer, which agents ask for at start and hourly; each agent takes it
// only when Core's current certificate verifies under it (see the agent's
// trust.go), and reports what it trusts with every request.

// trustSetting is the mode Core sends agents; "" leaves each agent's own.
func (m *Module) trustSetting(ctx context.Context) string {
	var mode string
	_ = m.DB.QueryRow(ctx, `SELECT mode FROM agent_trust`).Scan(&mode)
	return mode
}

// TrustServer is one agent in the Agent Trust overview.
type TrustServer struct {
	ID       string    `json:"id"`
	Name     string    `json:"name"`
	Online   bool      `json:"online"`
	LastSeen time.Time `json:"lastSeen"`
	// Trust is what the agent reports it trusts: pinned, both or public
	// ("" for agents from before Agent Trust).
	Trust   string        `json:"trust"`
	Problem *TrustProblem `json:"problem,omitempty"`
}

// TrustProblem is an agent's latest report that it cannot verify Core's
// certificate although the system's authorities trust it.
type TrustProblem struct {
	Issuer string    `json:"issuer"`
	At     time.Time `json:"at"`
}

// PublicCheck is what Core found when it verified its own public address
// against the system's authorities.
type PublicCheck struct {
	URL       string    `json:"url"`
	Trusted   bool      `json:"trusted"`
	Issuer    string    `json:"issuer,omitempty"`
	Error     string    `json:"error,omitempty"`
	CheckedAt time.Time `json:"checkedAt"`
}

// TrustOverview is the Agent Trust card.
type TrustOverview struct {
	// Mode is what Core sends agents ("" sends nothing).
	Mode      string        `json:"mode"`
	UpdatedBy string        `json:"updatedBy"`
	UpdatedAt *time.Time    `json:"updatedAt"`
	Servers   []TrustServer `json:"servers"`
	// Public is the check of Core's public address, when it has one.
	Public *PublicCheck `json:"public,omitempty"`
	// Warning says when agents will stop reaching Core, such as Core's
	// address being publicly trusted while agents pin its own authority.
	Warning string `json:"warning,omitempty"`
}

// currentProblem is a reported trust problem, unless the agent has reached
// Core since (which clears it) or it is older than a day.
func currentProblem(issuer string, at *time.Time, seen time.Time) *TrustProblem {
	if issuer == "" || at == nil || at.Before(seen) || time.Since(*at) > 24*time.Hour {
		return nil
	}
	return &TrustProblem{Issuer: issuer, At: *at}
}

// trustProblem records an agent's report that it cannot verify Core's
// certificate. The report is signed by the agent but came over a
// connection the agent does not trust, so it is only shown, at most once a
// minute per agent.
func (m *Module) trustProblem(w http.ResponseWriter, r *http.Request, id string, body []byte) {
	var in agentprotocol.TrustProblem
	if json.Unmarshal(body, &in) != nil {
		platform.Error(w, 400, "Invalid trust problem")
		return
	}
	issuer := strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, in.Issuer)
	if len(issuer) > 200 {
		issuer = issuer[:200]
	}
	if issuer == "" {
		issuer = "an unknown authority"
	}
	// The next request it makes is written in full, which clears the
	// problem once it is over.
	m.seenWrites.Delete(id)
	_, _ = m.DB.Exec(r.Context(), `UPDATE agents SET trust_problem=$2,trust_problem_at=now() WHERE id=$1 AND NOT revoked AND (trust_problem_at IS NULL OR trust_problem_at<now()-interval '1 minute')`, id, issuer)
	w.WriteHeader(204)
}

func (m *Module) getTrust(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	o, err := m.trustOverview(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load agent trust")
		return
	}
	platform.JSON(w, 200, o)
}

func (m *Module) trustOverview(ctx context.Context) (TrustOverview, error) {
	o := TrustOverview{Servers: []TrustServer{}}
	_ = m.DB.QueryRow(ctx, `SELECT mode,updated_by,updated_at FROM agent_trust`).Scan(&o.Mode, &o.UpdatedBy, &o.UpdatedAt)
	rows, err := m.DB.Query(ctx, `SELECT a.id::text,e.name,a.last_seen,a.mode,a.checkin_seconds,a.trust_mode,a.trust_problem,a.trust_problem_at FROM agents a JOIN environments e ON e.id=a.id
 WHERE NOT a.revoked AND e.kind<>'kubernetes' ORDER BY e.name`)
	if err != nil {
		return o, err
	}
	defer rows.Close()
	pinned := 0
	for rows.Next() {
		var s TrustServer
		var mode, issuer string
		var seconds int
		var at *time.Time
		if err = rows.Scan(&s.ID, &s.Name, &s.LastSeen, &mode, &seconds, &s.Trust, &issuer, &at); err != nil {
			return o, err
		}
		window := 60 * time.Second
		if mode == "async" {
			window = time.Duration(seconds*2+60) * time.Second
		}
		s.Online = time.Since(s.LastSeen) < window
		s.Problem = currentProblem(issuer, at, s.LastSeen)
		if s.Trust == agentprotocol.TrustPinned {
			pinned++
		}
		o.Servers = append(o.Servers, s)
	}
	if err = rows.Err(); err != nil {
		return o, err
	}
	o.Public = m.checkPublic(ctx)
	if o.Public != nil && o.Public.Trusted && pinned > 0 && o.Mode != agentprotocol.TrustBoth && o.Mode != agentprotocol.TrustPublic {
		o.Warning = "Core's address has a publicly trusted certificate, but some agents trust only Core's own authority and will refuse it. Tell agents Core now uses a publicly trusted certificate."
	}
	return o, nil
}

func (m *Module) setTrust(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Mode string `json:"mode"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Mode != "" && !agentprotocol.ValidTrust(in.Mode) {
		platform.Error(w, 400, "Mode must be pinned, both or public")
		return
	}
	if m.StepUp == nil || !m.StepUp(w, r) {
		if m.StepUp == nil {
			platform.Error(w, 403, "Agent trust cannot be changed on this Core")
		}
		return
	}
	before := m.trustSetting(r.Context())
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO agent_trust(mode,updated_by,updated_at) VALUES($1,$2,now())
 ON CONFLICT(singleton) DO UPDATE SET mode=EXCLUDED.mode,updated_by=EXCLUDED.updated_by,updated_at=EXCLUDED.updated_at`, in.Mode, platform.CurrentUser(r).Username); err != nil {
		platform.Error(w, 500, "Could not save agent trust")
		return
	}
	_ = platform.AuditTx(r.Context(), m.DB, r, "agents.trust", "agent-trust", "changed", map[string]string{"mode": before}, map[string]string{"mode": in.Mode})
	o, err := m.trustOverview(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load agent trust")
		return
	}
	platform.JSON(w, 200, o)
}

// installTrust decides how an install command for an agent reaching Core at
// core trusts it. publicCert: that address answers with a publicly trusted
// certificate (such as a proxy in front of Core), so the command needs no
// pinned download. systemRoots: the agent must also trust the system's
// authorities, because an administrator chose both or public, or, with no
// choice made, because of publicCert; otherwise the agent pins the
// authority Core sends at enrolment and refuses that certificate. Choosing
// pinned keeps both false.
func (m *Module) installTrust(ctx context.Context, core string) (systemRoots, publicCert bool) {
	mode := m.trustSetting(ctx)
	if mode == agentprotocol.TrustPinned {
		return false, false
	}
	p := m.checkAddress(ctx, core)
	publicCert = p != nil && p.Trusted
	return publicCert || mode == agentprotocol.TrustBoth || mode == agentprotocol.TrustPublic, publicCert
}

// trustProbe caches each address's check for an hour.
type trustProbe struct {
	mu      sync.Mutex
	results map[string]*PublicCheck
}

// probePublic verifies a TLS connection to address (host:port) for host
// against the system's authorities; tests replace it.
var probePublic = func(ctx context.Context, host, address string) (issuer string, err error) {
	dialer := &tls.Dialer{NetDialer: netguard.Guard(&net.Dialer{Timeout: 10 * time.Second}), Config: &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}}
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	chain := conn.(*tls.Conn).ConnectionState().VerifiedChains
	if len(chain) > 0 && len(chain[0]) > 1 {
		return issuerName(chain[0][1]), nil
	}
	return "", nil
}

func issuerName(c *x509.Certificate) string {
	if c.Subject.CommonName != "" {
		return c.Subject.CommonName
	}
	return c.Subject.String()
}

// checkPublic verifies Core's public address (PublicURL) against the
// system's authorities, at most hourly. Nil when Core has no HTTPS address.
func (m *Module) checkPublic(ctx context.Context) *PublicCheck {
	if m.PublicURL == nil {
		return nil
	}
	return m.checkAddress(ctx, m.PublicURL(ctx))
}

// checkAddress verifies an HTTPS address agents reach Core at against the
// system's authorities, at most hourly per host. Nil for any other address.
func (m *Module) checkAddress(ctx context.Context, address string) *PublicCheck {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		return nil
	}
	m.probe.mu.Lock()
	defer m.probe.mu.Unlock()
	if p := m.probe.results[u.Host]; p != nil && time.Since(p.CheckedAt) < time.Hour {
		return p
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	p := &PublicCheck{URL: u.Host, CheckedAt: time.Now()}
	issuer, err := probePublic(pctx, u.Hostname(), net.JoinHostPort(u.Hostname(), port))
	if err != nil {
		p.Error = err.Error()
	} else {
		p.Trusted, p.Issuer = true, issuer
	}
	if m.probe.results == nil {
		m.probe.results = map[string]*PublicCheck{}
	}
	m.probe.results[u.Host] = p
	return p
}
