package remote

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sync"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// everyonePrincipal is the Everyone group (auth.EveryoneID). A policy that
// reaches someone only through it never lets them see or ask for more.
const everyonePrincipal = "group:00000000-0000-4000-8000-0000000000e0"

// gate holds what deciding a person's access needs, read once per
// request: their standing Connect access, the folders, the policies and
// their approved requests.
type gate struct {
	u          platform.User
	principals []string
	standing   map[string]bool
	folders    map[string]Folder
	policies   []Policy
	grants     map[string]AccessRequest
	reach      map[string]bool
	now        time.Time
	// freeze caches why a change freeze closes a Server (frozen).
	freeze map[string]string
	// mu guards reach and freeze: a cached gate serves several live checks at once.
	mu sync.Mutex
}

func (m *Module) gateFor(ctx context.Context, u platform.User) (*gate, error) {
	g := &gate{u: u, reach: map[string]bool{}, now: m.now()}
	var err error
	if g.folders, err = m.folders(ctx); err != nil {
		return nil, err
	}
	if u.Role != "admin" {
		if g.standing, err = m.grants(ctx, u); err != nil {
			return nil, err
		}
	}
	if g.principals, err = m.principalsOf(ctx, u.ID); err != nil {
		return nil, err
	}
	if g.policies, err = m.policies(ctx, true); err != nil {
		return nil, err
	}
	if g.grants, err = m.activeGrants(ctx, u.ID); err != nil {
		return nil, err
	}
	return g, nil
}

// gateTTL is how long a live check reuses a person's gate: one pass over
// many sessions reads their access once, not once per session.
const gateTTL = 5 * time.Second

type cachedGate struct {
	g  *gate
	at time.Time
}

// liveGate is gateFor for live checks, reused for gateTTL. Launches,
// requests and revocations always read afresh.
func (m *Module) liveGate(ctx context.Context, u platform.User) (*gate, error) {
	key := fmt.Sprintf("%d|%s|%s", tenant.Of(ctx), u.ID, u.Role)
	m.gateMu.Lock()
	if c, ok := m.gates[key]; ok && time.Since(c.at) < gateTTL {
		m.gateMu.Unlock()
		return c.g, nil
	}
	m.gateMu.Unlock()
	g, err := m.gateFor(ctx, u)
	if err != nil {
		return nil, err
	}
	m.gateMu.Lock()
	if m.gates == nil || len(m.gates) > 10000 {
		m.gates = map[string]cachedGate{}
	}
	m.gates[key] = cachedGate{g: g, at: time.Now()}
	m.gateMu.Unlock()
	return g, nil
}

// forgetGates drops cached gates, when access changes.
func (m *Module) forgetGates() {
	m.gateMu.Lock()
	m.gates = nil
	m.gateMu.Unlock()
}

// verdict is what a person may do with one connection.
type verdict struct {
	// Visible: they may see it (and so ask for it). Hidden connections
	// answer as if they did not exist.
	Visible bool
	// Open: they may open it now; Why says why not.
	Open bool
	Why  string
	// Request and BreakGlass: a policy lets them ask for it, or use
	// break-glass on it.
	Request    bool
	BreakGlass bool
	// Grant is the approved request that lets them in, if that is how.
	Grant    *AccessRequest
	Controls Controls
	// Standing: their own Connect access (or their role) lets them in, so
	// an access review may count the launch as a use of it.
	Standing bool
}

// fingerprint is what an access request was approved for: the
// connection's server, host, port, login, Credential and protocol, and
// the length asked for. A grant whose connection changed since no longer
// counts.
func fingerprint(c Connection, minutes int) string {
	h := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%d\x00%s\x00%s\x00%s\x00%s\x00%d",
		c.EnvironmentID, c.Host, c.Port, c.Login, c.Workspace, c.Credential, c.Protocol, minutes)))
	return hex.EncodeToString(h[:])
}

// validGrant reports whether an approved request still lets the person in:
// the connection is what was approved, and a policy still asks for
// approval (or allows break-glass, for a break-glass use) there.
func validGrant(q AccessRequest, c Connection, ctl Controls) bool {
	if q.Fingerprint == "" || q.Fingerprint != fingerprint(c, q.Minutes) {
		return false
	}
	if q.BreakGlass {
		return ctl.BreakGlass
	}
	// A port forward always asks for approval.
	return ctl.ApprovalRequired || c.Protocol == "tcp"
}

func (g *gate) reaches(ctx context.Context, m *Module, envID string) bool {
	if g.u.Role == "admin" {
		return true
	}
	g.mu.Lock()
	ok, seen := g.reach[envID]
	g.mu.Unlock()
	if !seen {
		ok = m.reaches(ctx, g.u, envID)
		g.mu.Lock()
		g.reach[envID] = ok
		g.mu.Unlock()
	}
	return ok
}

// judge decides one connection. Policies only narrow: standing Connect
// access, or an approved request a policy allows, is still needed, and so
// is the Terminal permission on the connection's server.
func (g *gate) judge(ctx context.Context, m *Module, c Connection) verdict {
	ctl := combine(g.policies, g.principals, c, g.folders, g.now)
	v := verdict{Controls: ctl, Request: ctl.Requestable, BreakGlass: ctl.BreakGlass}
	standing := g.u.Role == "admin" || granted(g.standing, g.folders, c)
	grant, hasGrant := g.grants[c.ID]
	hasGrant = hasGrant && validGrant(grant, c, ctl)
	v.Visible = standing || hasGrant || v.Request || v.BreakGlass
	if v.Visible && !g.reaches(ctx, m, c.EnvironmentID) {
		return verdict{}
	}
	if !v.Visible {
		return v
	}
	switch {
	case hasGrant && grant.BreakGlass:
		v.Open, v.Grant = true, &grant
	case hasGrant && !ctl.InHours:
		v.Why = "This connection may be opened only in the hours its policy sets"
	case hasGrant:
		v.Open, v.Grant = true, &grant
	case !standing:
		v.Why = "Request access to open this connection"
	case c.Protocol == "tcp":
		// A port forward is always temporary and approved (RA5): standing
		// access, administrators' included, lets a person ask, not open.
		v.Why = "A port forward needs an approved access request"
		v.Request = true
	case ctl.ApprovalRequired:
		v.Why = "This connection needs an approved access request"
		v.Request = true
	case !ctl.InHours:
		v.Why = "This connection may be opened only in the hours its policy sets"
	default:
		v.Open, v.Standing = true, true
	}
	if v.Open && !ctl.ProtocolAllowed {
		v.Open, v.Grant, v.Standing, v.Why = false, nil, false, "A policy does not allow "+c.Protocol+" here"
	}
	// Break-glass goes through a change freeze; nothing else does.
	if v.Open && ctl.ChangeFreezes && !(v.Grant != nil && v.Grant.BreakGlass) {
		if why := g.frozen(ctx, m, c.EnvironmentID); why != "" {
			v.Open, v.Grant, v.Standing, v.Why = false, nil, false, why
		}
	}
	return v
}

// judgeServer decides a terminal on a Server opened any other way than
// from a connection (the Terminals page, the CLI, the desktop app, API
// keys, container and pod terminals): it is held to the policies of the
// Server's own connection. The Terminal permission is its access, so only
// the policies' hours (Change Calendar windows included), protocol,
// approval, change freezes and controls apply, as for a connection.
func (g *gate) judgeServer(ctx context.Context, m *Module, c Connection) verdict {
	ctl := combine(g.policies, g.principals, c, g.folders, g.now)
	v := verdict{Visible: true, Controls: ctl, BreakGlass: ctl.BreakGlass}
	if len(ctl.Policies) == 0 {
		v.Open = true
		return v
	}
	grant, hasGrant := g.grants[c.ID]
	hasGrant = hasGrant && validGrant(grant, c, ctl)
	switch {
	case hasGrant && grant.BreakGlass:
		v.Open, v.Grant = true, &grant
	case hasGrant && !ctl.InHours:
		v.Why = "This Server may be opened only in the hours its policy sets"
	case hasGrant:
		v.Open, v.Grant = true, &grant
	case ctl.ApprovalRequired:
		v.Why, v.Request = "This Server needs an approved access request: request access to its connection in Remote Access", true
	case !ctl.InHours:
		v.Why = "This Server may be opened only in the hours its policy sets"
	default:
		v.Open = true
	}
	if v.Open && !ctl.ProtocolAllowed {
		v.Open, v.Grant, v.Why = false, nil, "A policy does not allow "+c.Protocol+" on this Server"
	}
	// The same freeze as for connections: break-glass is the only way
	// through, on every way onto the Server.
	if v.Open && ctl.ChangeFreezes && !(v.Grant != nil && v.Grant.BreakGlass) {
		if why := g.frozen(ctx, m, c.EnvironmentID); why != "" {
			v.Open, v.Grant, v.Why = false, nil, why
		}
	}
	return v
}
