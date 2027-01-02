package remote

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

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
	return m.resolve(ctx, u, id, false)
}

// Recheck is Resolve for the live check of an open session: it reuses the
// person's access for a few seconds, so one pass reads it once.
func (m *Module) Recheck(ctx context.Context, u platform.User, id string) (terminals.RemoteTarget, error) {
	return m.resolve(ctx, u, id, true)
}

// errUnavailable marks a check that could not be made (the database did
// not answer), as opposed to a refusal: the live check keeps a session
// through a short outage and ends it only if the outage lasts.
func errUnavailable(what string, err error) error {
	return fmt.Errorf("%w: %s: %v", platform.ErrCheckUnavailable, what, err)
}

func (m *Module) resolve(ctx context.Context, u platform.User, id string, live bool) (terminals.RemoteTarget, error) {
	if id = strings.TrimSpace(id); isAssist(id) {
		return m.resolveAssist(ctx, u, id, live)
	}
	c, err := m.one(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return terminals.RemoteTarget{}, &terminals.RemoteError{Status: 404, Message: "Connection not found"}
	}
	if err != nil {
		return terminals.RemoteTarget{}, errUnavailable("could not load the connection", err)
	}
	// Connect access, an approved access request and the access policies
	// decide, for administrators too when a policy names them. This also
	// runs as the live check, so a session ends when they stop allowing it.
	var g *gate
	if live {
		g, err = m.liveGate(ctx, u)
	} else {
		g, err = m.gateFor(ctx, u)
	}
	if err != nil {
		return terminals.RemoteTarget{}, errUnavailable("could not check Connect access", err)
	}
	v := g.judge(ctx, m, c)
	if !v.Visible {
		return terminals.RemoteTarget{}, &terminals.RemoteError{Status: 404, Message: "Connection not found"}
	}
	if !v.Open {
		re := &terminals.RemoteError{Status: 403, Message: v.Why}
		if v.Request {
			re.Request = c.ID
		}
		return terminals.RemoteTarget{}, re
	}
	t := target(c, v)
	// A port forward's traffic cannot be recorded: required recording
	// refuses it, and ends one already open at the live check.
	if forwardRefused(c, t) {
		return t, &terminals.RemoteError{Status: 403, Message: errForwardRecording.Error()}
	}
	if !Launchable(c.Protocol) {
		return t, &terminals.RemoteError{Status: 400, Message: strings.ToUpper(c.Protocol) + " connections cannot be launched yet"}
	}
	if terminals.Graphical(c.Protocol) && !live {
		if _, _, err := m.gateway(ctx); err != nil {
			return t, &terminals.RemoteError{Status: 409, Message: err.Error()}
		}
		if c.Protocol == "rdp" && c.Credential == "" {
			return t, &terminals.RemoteError{Status: 409, Message: "The connection has no Remote Desktop Credential; an administrator chooses one"}
		}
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

// forwardRefused reports a port forward where recording is required.
func forwardRefused(c Connection, t terminals.RemoteTarget) bool {
	return c.Protocol == "tcp" && (t.RecordingRequired || c.Recording == "required")
}

// target is what a terminal needs of a connection and its verdict.
func target(c Connection, v verdict) terminals.RemoteTarget {
	t := terminals.RemoteTarget{ID: c.ID, Name: c.Name, EnvironmentID: c.EnvironmentID, Protocol: c.Protocol, Host: c.Host, Port: c.Port, Login: c.Login,
		Workspace: c.Workspace, Credential: c.Credential, Standing: v.Standing,
		StepUp: v.Controls.StepUp, RecordingRequired: v.Controls.RecordingRequired, Policies: v.Controls.Policies,
		MaxDuration: time.Duration(v.Controls.MaxMinutes) * time.Minute, IdleTimeout: time.Duration(v.Controls.IdleMinutes) * time.Minute,
		Clipboard: v.Controls.Clipboard, ClipboardKB: v.Controls.ClipboardKB, FileTransfer: v.Controls.FileTransfer, TransferMB: v.Controls.TransferMB,
		Audio: v.Controls.Audio, Drive: v.Controls.Drive, Resize: !v.Controls.FixedSize, VNCWithoutCredential: v.Controls.VNCWithoutCredential,
		SharedTyping: v.Controls.SharedTyping, Commands: v.Controls.Commands, BlockedExtensions: v.Controls.BlockedExtensions, ScanDownloads: v.Controls.ScanFiles}
	if t.Host == "" && terminals.Graphical(c.Protocol) {
		// Not the agent's shell: the server's own desktop.
		t.Host = desktopHost(c)
	}
	if v.Grant != nil {
		t.Grant = v.Grant.ID
		if v.Grant.ExpiresAt != nil {
			t.Until = *v.Grant.ExpiresAt
		}
	}
	return t
}

// ServerPolicy holds a terminal on a Server that was not opened from a
// connection (the Terminals page, the CLI, the desktop app, API keys,
// container terminals) to the access policies of the Server's own
// connection. It returns nil when no policy applies, the controls to keep
// when one does, and a *terminals.RemoteError when the policies refuse
// it. A Server without its own connection (one not agent-managed) has no
// policies. live reuses the person's access for a few seconds.
func (m *Module) ServerPolicy(ctx context.Context, u platform.User, envID string, live bool) (*terminals.RemoteTarget, error) {
	c, err := m.one(ctx, inventoryPrefix+envID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, errUnavailable("could not load the Server's connection", err)
	}
	var g *gate
	if live {
		g, err = m.liveGate(ctx, u)
	} else {
		g, err = m.gateFor(ctx, u)
	}
	if err != nil {
		return nil, errUnavailable("could not check the access policies", err)
	}
	v := g.judgeServer(ctx, m, c)
	if len(v.Controls.Policies) == 0 {
		return nil, nil
	}
	if !v.Open {
		re := &terminals.RemoteError{Status: 403, Message: v.Why}
		if v.Request {
			re.Request = c.ID
		}
		return nil, re
	}
	t := target(c, v)
	return &t, nil
}

// WayIn decides a way onto a Server that is not a terminal and cannot keep
// a policy's controls (one-off container and pod commands, Kubernetes
// exec consoles, plugin consoles): refused when the policies refuse a
// terminal there (a change freeze included), and when they set hours,
// Change Calendar windows or freezes, approval, recording, a recent
// sign-in or session limits it cannot keep.
func (m *Module) WayIn(r *http.Request, envID string) error {
	ctx := r.Context()
	u := person(r)
	t, err := m.ServerPolicy(ctx, u, envID, false)
	if err != nil {
		var re *terminals.RemoteError
		if errors.As(err, &re) {
			return re
		}
		return &terminals.RemoteError{Status: 500, Message: "Could not check the access policies"}
	}
	if t == nil {
		return nil
	}
	c, err := m.one(ctx, inventoryPrefix+envID)
	if err != nil {
		return &terminals.RemoteError{Status: 500, Message: "Could not check the access policies"}
	}
	g, err := m.gateFor(ctx, u)
	if err != nil {
		return &terminals.RemoteError{Status: 500, Message: "Could not check the access policies"}
	}
	if keepsOnlyTerminals(g.policies, g.principals, c, g.folders) {
		return &terminals.RemoteError{Status: 403, Message: "An access policy sets controls on this Server that only a terminal keeps. Open a terminal instead."}
	}
	return nil
}

// keepsOnlyTerminals reports whether a policy that applies sets anything a
// one-off command or console cannot keep.
func keepsOnlyTerminals(list []Policy, principals []string, c Connection, folders map[string]Folder) bool {
	for _, p := range list {
		if !p.Enabled || !p.names(principals) || !p.covers(c, folders) {
			continue
		}
		// Hours, Change Calendar windows and freezes end a session when
		// they close; a one-off command or console cannot be ended.
		if len(p.Days) > 0 || len(p.ChangeWindows) > 0 || p.ChangeFreezes || p.ApprovalRequired || p.RecordingRequired || p.StepUp || p.MaxMinutes > 0 || p.IdleMinutes > 0 {
			return true
		}
	}
	return false
}

// Open logs in to a connection's host through its server's agent, with the
// connection's SSH Credential read as the person launching it (who needs
// use access to it). The Credential's allowed hosts and pinned host keys
// apply, and the use is recorded.
func (m *Module) Open(ctx context.Context, u platform.User, t *terminals.RemoteTarget, agentID, terminalID string, cols, rows int) (terminal.Session, error) {
	if isAssist(t.ID) {
		return m.openAssist(ctx, u, t, agentID, terminalID)
	}
	if m.Jump == nil || m.Resources == nil {
		return nil, errors.New("Remote Access cannot reach hosts through servers here")
	}
	c, err := m.one(ctx, t.ID)
	if err != nil {
		return nil, errors.New("The connection is gone")
	}
	if terminals.Graphical(c.Protocol) {
		return m.openDesktop(ctx, u, t, c, agentID, terminalID)
	}
	if c.Protocol == "tcp" {
		// Each connection of the forward goes through the Server's agent
		// and the host rules, as a terminal does.
		host, port := c.Host, c.Port
		return openForward(t, c, func(ctx context.Context) (net.Conn, error) { return m.Jump(ctx, agentID, host, port) })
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
	if c.Protocol == "sftp" {
		s, err := newFilesSession(client, *t)
		done(err)
		return s, err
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
	// Only the person's own Connect access counts as a use of it, for
	// access reviews: not an administrator's role or an access request.
	if outcome == "success" && t.Standing {
		m.used(ctx, person(r), t.ID)
	}
	if err := platform.WriteAudit(ctx, m.DB, platform.Entry(r, "remote.connection.launch", "remote-connection:"+t.ID, outcome, details)); err != nil {
		slog.ErrorContext(ctx, "Remote Access: could not audit a launch", "connection", t.ID, "error", err)
	}
}
