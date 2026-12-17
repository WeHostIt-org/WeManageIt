package remote

import (
	"context"
	"time"

	"wemanageit/internal/platform"
)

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
	g.principals = []string{"user:" + u.ID}
	if m.Principals != nil {
		g.principals = m.Principals(ctx, u.ID)
	}
	if g.policies, err = m.policies(ctx, true); err != nil {
		return nil, err
	}
	if g.grants, err = m.activeGrants(ctx, u.ID); err != nil {
		return nil, err
	}
	return g, nil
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
}

// judge decides one connection. Policies only narrow: standing Connect
// access, or an approved request a policy allows, is still needed, and so
// is the Terminal permission on the connection's server.
func (g *gate) judge(ctx context.Context, m *Module, c Connection) verdict {
	ctl := combine(g.policies, g.principals, c, g.folders, g.now)
	v := verdict{Controls: ctl, Request: ctl.ApprovalRequired, BreakGlass: ctl.BreakGlass}
	standing := g.u.Role == "admin" || granted(g.standing, g.folders, c)
	grant, hasGrant := g.grants[c.ID]
	v.Visible = standing || hasGrant || v.Request || v.BreakGlass
	if v.Visible && g.u.Role != "admin" {
		ok, seen := g.reach[c.EnvironmentID]
		if !seen {
			ok = m.reaches(ctx, g.u, c.EnvironmentID)
			g.reach[c.EnvironmentID] = ok
		}
		if !ok {
			return verdict{}
		}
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
	case ctl.ApprovalRequired:
		v.Why = "This connection needs an approved access request"
	case !ctl.InHours:
		v.Why = "This connection may be opened only in the hours its policy sets"
	default:
		v.Open = true
	}
	if v.Open && !ctl.ProtocolAllowed {
		v.Open, v.Grant, v.Why = false, nil, "A policy does not allow "+c.Protocol+" here"
	}
	return v
}
