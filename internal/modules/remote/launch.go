package remote

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/modules/terminals"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/sshdial"
	"wemanageit/internal/terminal"
)

// Resolve finds a connection u may launch: one they hold Connect access
// to (administrators hold it on every one), on a server they may already
// open terminals on. A connection they may not use is reported as not
// found, so its name and host stay hidden.
func (m *Module) Resolve(ctx context.Context, u platform.User, id string) (terminals.RemoteTarget, error) {
	c, err := m.one(ctx, strings.TrimSpace(id))
	if err != nil {
		return terminals.RemoteTarget{}, &terminals.RemoteError{Status: 404, Message: "Connection not found"}
	}
	// Connect access, an approved access request and the access policies
	// decide, for administrators too when a policy names them. This also
	// runs as the live check, so a session ends when they stop allowing it.
	g, err := m.gateFor(ctx, u)
	if err != nil {
		return terminals.RemoteTarget{}, errors.New("could not check Connect access")
	}
	v := g.judge(ctx, m, c)
	if !v.Visible {
		return terminals.RemoteTarget{}, &terminals.RemoteError{Status: 404, Message: "Connection not found"}
	}
	if !v.Open {
		return terminals.RemoteTarget{}, &terminals.RemoteError{Status: 403, Message: v.Why}
	}
	t := terminals.RemoteTarget{ID: c.ID, Name: c.Name, EnvironmentID: c.EnvironmentID, Protocol: c.Protocol, Host: c.Host, Port: c.Port, Login: c.Login,
		Workspace: c.Workspace, Credential: c.Credential,
		StepUp: v.Controls.StepUp, RecordingRequired: v.Controls.RecordingRequired, Policies: v.Controls.Policies,
		MaxDuration: time.Duration(v.Controls.MaxMinutes) * time.Minute, IdleTimeout: time.Duration(v.Controls.IdleMinutes) * time.Minute}
	if v.Grant != nil {
		t.Grant = v.Grant.ID
		if v.Grant.ExpiresAt != nil {
			t.Until = *v.Grant.ExpiresAt
		}
	}
	if !Launchable(c.Protocol) {
		return t, &terminals.RemoteError{Status: 400, Message: strings.ToUpper(c.Protocol) + " connections cannot be launched yet"}
	}
	if _, ok := m.agentServer(ctx, c.EnvironmentID); !ok {
		return t, &terminals.RemoteError{Status: 409, Message: "The connection's server is gone or no longer agent-managed"}
	}
	if c.Host != "" {
		// Saved before a rule tightened, or changed in the database: the
		// host is checked again on every launch.
		if _, err := CheckHost(c.Host); err != nil {
			return t, &terminals.RemoteError{Status: 400, Message: err.Error()}
		}
	}
	return t, nil
}

// Open logs in to a connection's host through its server's agent, with the
// connection's SSH Credential read as the person launching it (who needs
// use access to it). The Credential's allowed hosts and pinned host keys
// apply, and the use is recorded.
func (m *Module) Open(ctx context.Context, u platform.User, t *terminals.RemoteTarget, agentID, terminalID string, cols, rows int) (terminal.Session, error) {
	if m.Jump == nil || m.Resources == nil {
		return nil, errors.New("Remote Access cannot reach hosts through servers here")
	}
	c, err := m.one(ctx, t.ID)
	if err != nil {
		return nil, errors.New("The connection is gone")
	}
	if err := m.credentialHere(ctx, c.Workspace, c.Credential); err != nil {
		return nil, err
	}
	use := credentials.Use{Workspace: c.Workspace, UserID: personOf(ctx).ID, Flow: "Remote connection " + c.Name, Node: "Remote Access", Credential: c.Credential}
	if use.UserID == "" {
		use.UserID = u.ID
	}
	done := func(err error) {
		if m.Service != nil {
			m.Service.Done(context.WithoutCancel(ctx), use, err)
		}
	}
	res, err := m.Resources.Resource(ctx, use, "ssh")
	if err != nil {
		done(err)
		return nil, err
	}
	login, err := sshdial.LoginOf(res.Name, res.AdminSaved, res.Values)
	if err != nil {
		done(err)
		return nil, err
	}
	t.User = login.User
	// The recording masks whatever the Credential holds.
	for _, k := range []string{"password", "passphrase", "privateKey"} {
		if v, _ := res.Values[k].(string); v != "" {
			t.Secrets = append(t.Secrets, v)
		}
	}
	// Refuse before opening anything when the Credential may not be used
	// for this host.
	if err = login.Allows(c.Host, c.Port); err != nil {
		done(err)
		return nil, err
	}
	conn, err := m.Jump(ctx, agentID, c.Host, c.Port)
	if err != nil {
		done(err)
		return nil, err
	}
	client, err := login.Over(ctx, conn, c.Host, c.Port, 30*time.Second)
	if err != nil {
		done(err)
		return nil, err
	}
	s, err := terminal.SSHShell(client, cols, rows)
	done(err)
	return s, err
}

// credentialHere checks that a connection's Credential still exists in
// the caller's tenant, before anything reads it.
func (m *Module) credentialHere(ctx context.Context, workspace, credential string) error {
	var one int
	if m.DB.QueryRow(ctx, `SELECT 1 FROM connection_resources WHERE id::text=$1 AND workspace_id::text=$2`+m.ownedBy(ctx, "connection_resources", "", 3),
		credential, workspace, int64(tenant.Of(ctx))).Scan(&one) != nil {
		return errors.New("The connection's Credential is gone")
	}
	return nil
}

// MayUse checks, for a live session, that the person may still use the
// connection's Credential (use access), without reading it.
func (m *Module) MayUse(ctx context.Context, u platform.User, t terminals.RemoteTarget) error {
	if t.Host == "" || t.Credential == "" {
		return nil
	}
	if err := m.credentialHere(ctx, t.Workspace, t.Credential); err != nil {
		return err
	}
	if c, ok := m.Resources.(interface {
		MayUse(ctx context.Context, userID, workspace, id string) error
	}); ok {
		return c.MayUse(ctx, u.ID, t.Workspace, t.Credential)
	}
	return nil
}

// Launched audits a launch. The details name the connection, its server,
// host and protocol, never a Credential's values.
func (m *Module) Launched(r *http.Request, t terminals.RemoteTarget, terminalID, outcome, reason string) {
	details := map[string]any{"connection": t.ID, "name": t.Name, "environmentId": t.EnvironmentID, "protocol": t.Protocol}
	if t.Host != "" {
		details["host"], details["port"] = t.Host, t.Port
	}
	if t.Login != "" {
		details["login"] = t.Login
	}
	if t.User != "" {
		// The user the Credential logged in as on the host.
		details["user"] = t.User
	}
	if terminalID != "" {
		details["terminal"] = terminalID
	}
	if reason != "" {
		details["reason"] = reason
	}
	if t.Grant != "" {
		// The access request (or break-glass use) that let them in.
		details["request"] = t.Grant
	}
	if len(t.Policies) > 0 {
		details["policies"] = t.Policies
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 10*time.Second)
	defer cancel()
	if outcome == "success" {
		m.used(ctx, person(r), t.ID)
	}
	if err := platform.WriteAudit(ctx, m.DB, platform.Entry(r, "remote.connection.launch", "remote-connection:"+t.ID, outcome, details)); err != nil {
		slog.ErrorContext(ctx, "Remote Access: could not audit a launch", "connection", t.ID, "error", err)
	}
}
