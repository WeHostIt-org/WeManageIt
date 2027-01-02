package remote

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/guac"
	"wemanageit/internal/modules/connresources"
	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/modules/terminals"
	"wemanageit/internal/platform"
	"wemanageit/internal/terminal"
)

// desktop is a graphical session: the Guacamole stream through guacd, and
// the relay that joins guacd to the desktop through the agent. Closing it
// closes both.
type desktop struct {
	*guac.Session
	rl *relay
	// forget takes it out of the module's live desktops.
	forget func()
}

func (d *desktop) Close() error {
	err := d.Session.Close()
	d.rl.Close()
	if d.forget != nil {
		d.forget()
	}
	return err
}

// liveDesktop is what a watcher needs to join a graphical session this
// Core runs: the gateway it runs on and guacd's connection ID.
type liveDesktop struct {
	set      GatewaySettings
	gw       Gateway
	id       string
	width    int
	height   int
	timezone string
	// watchers is how many watch it now, at most maxWatchersPerSession
	// (under liveMu).
	watchers int
}

// watchDesktop joins a live graphical session read only, for a watcher,
// within the watchers a session may have; release gives the place back
// once the watch ends.
// The watch ends when the session does (guacd drops joined users then).
func (m *Module) watchDesktop(ctx context.Context, terminalID string) (s *guac.Session, release func(), err error) {
	m.liveMu.Lock()
	ld, ok := m.desktops[terminalID]
	if !ok || ld.id == "" {
		m.liveMu.Unlock()
		return nil, nil, errors.New("The session has ended")
	}
	if ld.watchers >= maxWatchersPerSession {
		m.liveMu.Unlock()
		return nil, nil, &terminals.RemoteError{Status: 429, Message: "This session has as many watchers as it may"}
	}
	ld.watchers++
	d := *ld
	m.liveMu.Unlock()
	var once sync.Once
	rel := func() {
		once.Do(func() {
			m.liveMu.Lock()
			ld.watchers--
			m.liveMu.Unlock()
		})
	}
	defer func() {
		if err != nil {
			rel()
		}
	}()
	conn, err := dialGateway(ctx, d.set, d.gw)
	if err != nil {
		return nil, nil, errors.New("Could not reach the graphical gateway")
	}
	jctx, cancel := context.WithTimeout(ctx, openWithin)
	defer cancel()
	s, err = guac.Join(jctx, conn, guac.JoinConfig{ID: d.id, Width: d.width, Height: d.height, Timezone: d.timezone, AttachWithin: attachWithin})
	if err != nil {
		conn.Close()
		return nil, nil, errors.New(strings.TrimPrefix(err.Error(), "guac: "))
	}
	return s, rel, nil
}

var _ terminal.Session = (*desktop)(nil)

// attachWithin is how long a graphical session waits for its browser
// before it ends: guacd itself gives up on a silent client soon after.
const attachWithin = 20 * time.Second

// openDesktop opens an RDP or VNC connection through the gateway. The
// Credential is read here, as the person launching, checked against its
// allowed hosts, and handed to guacd only: the browser gets the drawing.
// guacd reaches the desktop through a one-time relay on Core that goes on
// through the connection's server's agent, so the same jump and host
// rules apply as for SSH.
func (m *Module) openDesktop(ctx context.Context, u platform.User, t *terminals.RemoteTarget, c Connection, agentID, terminalID string) (terminal.Session, error) {
	// Refused before the Credential is read when no gateway could use it.
	if _, _, err := m.gateway(ctx); err != nil {
		return nil, err
	}
	params := map[string]string{}
	if c.Credential != "" {
		if err := m.credentialHere(ctx, c.Workspace, c.Credential); err != nil {
			return nil, err
		}
		use := credentials.Use{Workspace: c.Workspace, UserID: personOf(ctx).ID, Flow: "Remote connection " + c.Name, Node: "Remote Access", Credential: c.Credential}
		if use.UserID == "" {
			use.UserID = u.ID
		}
		res, err := m.Resources.Resource(ctx, use, "remote_desktop")
		done := func(err error) {
			if m.Service != nil {
				m.Service.Done(context.WithoutCancel(ctx), use, err)
			}
		}
		if err != nil {
			done(err)
			return nil, err
		}
		get := func(k string) string { s, _ := res.Values[k].(string); return s }
		hosts, err := connresources.ParseHosts(get("allowedHosts"))
		if err == nil && !connresources.HostAllowed(hosts, &url.URL{Scheme: c.Protocol, Host: net.JoinHostPort(desktopHost(c), strconv.Itoa(c.Port))}) {
			err = errors.New("the Remote Desktop Credential " + res.Name + " may not be used for " + net.JoinHostPort(desktopHost(c), strconv.Itoa(c.Port)) + "; add the host to its allowed hosts")
		}
		done(err)
		if err != nil {
			return nil, err
		}
		params["username"], params["password"] = strings.TrimSpace(get("user")), get("password")
		if c.Protocol == "rdp" {
			params["domain"] = strings.TrimSpace(get("domain"))
		}
		t.User = params["username"]
	} else if c.Protocol == "rdp" {
		return nil, errors.New("The connection has no Remote Desktop Credential")
	} else if !t.VNCWithoutCredential {
		// Whoever reaches a VNC desktop without a password uses it: an
		// access policy has to allow that explicitly.
		return nil, errors.New("The connection has no Remote Desktop Credential, and no access policy allows VNC without one")
	}
	if c.Protocol == "rdp" && c.Certificate == "tofu" && len(c.Fingerprints) == 0 {
		if err := m.pinFirst(ctx, &c, agentID); err != nil {
			return nil, err
		}
	}
	return m.throughGateway(ctx, u, t, c, terminalID, params, func(ctx context.Context) (net.Conn, error) { return m.reachDesktop(ctx, agentID, c) })
}

// desktopHost names where a desktop is: its host, or the server itself when
// the connection is to the server's own desktop. It is never empty, which
// would mean the agent's shell.
func desktopHost(c Connection) string {
	if c.Host != "" {
		return c.Host
	}
	if c.Environment == "" {
		return "server"
	}
	return strings.ToLower(c.Environment)
}

// reachDesktop connects to a desktop through the connection's agent: to a
// host on its network, or to its own port, which its options allow.
func (m *Module) reachDesktop(ctx context.Context, agentID string, c Connection) (net.Conn, error) {
	if c.Host != "" {
		return m.Jump(ctx, agentID, c.Host, c.Port)
	}
	if m.Tunnel == nil {
		return nil, errors.New("Remote Access cannot reach a server's own desktop here")
	}
	return m.Tunnel(ctx, agentID, c.Port)
}

// throughGateway opens a desktop that dial reaches. login are the values
// of its login, and win over what the connection and rights decide.
func (m *Module) throughGateway(ctx context.Context, u platform.User, t *terminals.RemoteTarget, c Connection, terminalID string, login map[string]string,
	dial func(ctx context.Context) (net.Conn, error)) (terminal.Session, error) {
	set, gw, err := m.gateway(ctx)
	if err != nil {
		return nil, err
	}
	// The relay: guacd connects here, from its one address, and Core goes
	// on through the agent.
	relayAddr, source := relayFor(set, gw)
	rl, err := newRelay(relayAddr, source, dial)
	if err != nil {
		return nil, err
	}
	relayHost, relayPort := rl.addr()
	rights := guac.Rights{Clipboard: t.Clipboard, ClipboardBytes: int64(t.ClipboardKB) << 10, FileTransfer: t.FileTransfer,
		TransferBytes: int64(t.TransferMB) << 20, Audio: t.Audio, Drive: t.Drive && t.FileTransfer && c.Protocol == "rdp", Resize: t.Resize}
	params := desktopParams(c, rights, drivePath(terminalID, t.MaxDuration, time.Now()))
	for k, v := range login {
		params[k] = v
	}
	params["hostname"], params["port"] = relayHost, strconv.Itoa(relayPort)
	if c.Protocol == "rdp" && c.Certificate == "ignore" {
		_ = platform.WriteAudit(context.WithoutCancel(ctx), m.DB, platform.AuditEntry{Actor: u.Username, ActorID: u.ID, Action: "remote.session.certificate.ignored",
			Resource: "remote-connection:" + t.ID, Outcome: "success", Details: map[string]any{"terminal": terminalID}})
	}
	conn, err := dialGateway(ctx, set, gw)
	if err != nil {
		rl.Close()
		return nil, errors.New("Could not reach the graphical gateway")
	}
	audit := m.transferAudit(u, t, terminalID)
	octx, cancel := context.WithTimeout(ctx, openWithin)
	defer cancel()
	s, err := guac.Open(octx, conn, guac.Config{Protocol: c.Protocol, Params: params, Rights: rights, Width: t.Width, Height: t.Height,
		Audit: audit, AttachWithin: attachWithin})
	if err != nil {
		conn.Close()
		rl.Close()
		return nil, errors.New(strings.TrimPrefix(err.Error(), "guac: "))
	}
	rl.handshakeDone()
	m.liveMu.Lock()
	if m.desktops == nil {
		m.desktops = map[string]*liveDesktop{}
	}
	m.desktops[terminalID] = &liveDesktop{set: set, gw: gw, id: s.ID, width: t.Width, height: t.Height}
	m.liveMu.Unlock()
	forget := func() {
		m.liveMu.Lock()
		delete(m.desktops, terminalID)
		m.liveMu.Unlock()
	}
	return &desktop{Session: s, rl: rl, forget: forget}, nil
}

// openWithin bounds the Guacamole handshake.
const openWithin = 20 * time.Second

// Mapped drives: one folder per session in guacd's memory-backed /tmp,
// named for the session and the time it ends at the latest. The add-on
// sweeps folders whose time has passed, and any over its size cap, every
// 30 seconds (docs/REMOTE-ACCESS.md, "Graphical sessions").
const driveLongest = 12 * time.Hour

func drivePath(terminalID string, max time.Duration, now time.Time) string {
	if max <= 0 || max > driveLongest {
		max = driveLongest
	}
	return "/tmp/wmi-drive-" + terminalID + "-" + strconv.FormatInt(now.Add(max+time.Minute).Unix(), 10)
}

// desktopParams are the guacd values the connection and the rights decide.
// Clipboard and file transfer are also filtered in Core (guac.filter), so
// a gateway that ignores a value still cannot pass what the rights refuse.
func desktopParams(c Connection, r guac.Rights, drive string) map[string]string {
	yes := func(b bool) string {
		if b {
			return "true"
		}
		return ""
	}
	p := map[string]string{
		"disable-copy":  yes(!r.Clipboard),
		"disable-paste": yes(!r.Clipboard),
		"read-only":     "",
	}
	switch c.Protocol {
	case "rdp":
		// NLA unless the connection chose TLS; the certificate is checked
		// unless the connection pins it or (administrators, audited)
		// ignores it.
		p["security"] = "nla"
		if c.RDPSecurity == "tls" {
			p["security"] = "tls"
		}
		p["ignore-cert"], p["cert-tofu"], p["cert-fingerprints"] = "", "", ""
		switch c.Certificate {
		case "ignore":
			p["ignore-cert"] = "true"
		case "pin", "tofu":
			// FreeRDP's accepted fingerprints: hash name, then the hex.
			fps := make([]string, len(c.Fingerprints))
			for i, f := range c.Fingerprints {
				fps[i] = "sha256:" + f
			}
			p["cert-fingerprints"] = strings.Join(fps, ",")
		}
		// No connection broker: a server redirection is followed by
		// FreeRDP itself, not guacd, and leads nowhere, since guacd's
		// network reaches only Core and the relay takes one connection.
		p["load-balance-info"], p["preconnection-blob"], p["gateway-hostname"] = "", "", ""
		p["disable-audio"] = yes(!r.Audio)
		p["enable-audio-input"] = ""
		p["enable-printing"] = ""
		p["disable-download"] = yes(!r.FileTransfer)
		p["disable-upload"] = yes(!r.FileTransfer)
		if r.Drive {
			p["enable-drive"], p["drive-name"] = "true", "WeManageIt"
			p["drive-path"], p["create-drive-path"] = drive, "true"
		}
		if r.Resize {
			p["resize-method"] = "display-update"
		}
	case "vnc":
		p["enable-audio"] = ""
		p["enable-sftp"] = ""
	}
	return p
}

// transferAudit records each clipboard copy and file a graphical session
// passed or refused: its kind, direction, name and size, never content.
func (m *Module) transferAudit(u platform.User, t *terminals.RemoteTarget, terminalID string) func(guac.Transfer) {
	return func(x guac.Transfer) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		action := "remote.session.clipboard"
		if x.Kind == "file" {
			action = "remote.session.file"
		}
		details := map[string]any{"connection": t.ID, "terminal": terminalID, "direction": x.Direction, "bytes": x.Bytes}
		if x.Name != "" {
			details["name"] = x.Name
		}
		if x.Reason != "" {
			details["reason"] = x.Reason
		}
		_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: u.Username, ActorID: u.ID, Action: action, Resource: "remote-connection:" + t.ID,
			Outcome: x.Outcome, Details: details})
	}
}
