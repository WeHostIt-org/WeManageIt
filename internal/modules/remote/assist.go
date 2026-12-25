package remote

import (
	"context"
	"errors"
	"net"
	"strings"
	"time"

	"wemanageit/internal/modules/terminals"
	"wemanageit/internal/platform"
	"wemanageit/internal/terminal"
)

// Remote assistance (docs/DEVICES.md): somebody at a device agreed to share
// their screen with one person for a while. The Devices module keeps those
// sessions; this file opens their screen through the graphical gateway like
// a VNC connection, for that person only. Nobody else watches it, nothing
// is copied through it, and it is recorded exactly when the person at the
// device was told so.

// assistPrefix starts the ID of an assistance session's connection.
const assistPrefix = "assist:"

func isAssist(id string) bool { return strings.HasPrefix(id, assistPrefix) }

// Assistance is an active session's screen.
type Assistance struct {
	Name     string
	DeviceID string
	// Port is on the device's loopback; Password lasts for the session.
	Port     int
	Password string
	Control  bool
	Recorded bool
	Until    time.Time
}

var errAssistGone = &terminals.RemoteError{Status: 404, Message: "The assistance session ended"}

// resolveAssist is resolve for an assistance session. The access policies of
// the device's own connection apply to it as to any terminal there.
func (m *Module) resolveAssist(ctx context.Context, u platform.User, id string, live bool) (terminals.RemoteTarget, error) {
	if m.Assist == nil {
		return terminals.RemoteTarget{}, errAssistGone
	}
	a, ok, err := m.Assist(ctx, u, id)
	if err != nil {
		return terminals.RemoteTarget{}, errUnavailable("could not read the assistance session", err)
	}
	if !ok {
		return terminals.RemoteTarget{}, errAssistGone
	}
	t := terminals.RemoteTarget{ID: id, Name: a.Name + " screen", EnvironmentID: a.DeviceID, Protocol: "vnc", Host: "localhost", Port: a.Port,
		RecordingRequired: a.Recorded, Until: a.Until}
	p, err := m.ServerPolicy(ctx, u, a.DeviceID, live)
	if err != nil {
		return terminals.RemoteTarget{}, err
	}
	if p != nil {
		if p.RecordingRequired && !a.Recorded {
			return t, &terminals.RemoteError{Status: 403, Message: errAssistRecording}
		}
		t.StepUp, t.Policies, t.MaxDuration, t.IdleTimeout, t.Grant = p.StepUp, p.Policies, p.MaxDuration, p.IdleTimeout, p.Grant
		if !p.Until.IsZero() && p.Until.Before(t.Until) {
			t.Until = p.Until
		}
	}
	if !live {
		if _, _, err := m.gateway(ctx); err != nil {
			return t, &terminals.RemoteError{Status: 409, Message: err.Error()}
		}
	}
	if _, ok := m.agentServer(ctx, a.DeviceID); !ok {
		return t, &terminals.RemoteError{Status: 409, Message: "The device is gone or no longer has an agent"}
	}
	return t, nil
}

const errAssistRecording = "This session must be recorded, and the person at the device was told that it is not. End it and ask again"

// openAssist opens the screen. The port and password are read again: a
// session that ended meanwhile opens nothing.
func (m *Module) openAssist(ctx context.Context, u platform.User, t *terminals.RemoteTarget, agentID, terminalID string) (terminal.Session, error) {
	if m.Assist == nil || m.Tunnel == nil {
		return nil, errAssistGone
	}
	a, ok, err := m.Assist(ctx, u, t.ID)
	if err != nil {
		return nil, err
	}
	if !ok || a.DeviceID != t.EnvironmentID || a.Port != t.Port {
		return nil, errAssistGone
	}
	params := map[string]string{"username": "", "password": a.Password, "read-only": "true"}
	if a.Control {
		params["read-only"] = ""
	}
	t.Secrets = append(t.Secrets, a.Password)
	port := a.Port
	return m.throughGateway(ctx, u, t, Connection{ID: t.ID, Name: t.Name, Protocol: "vnc"}, terminalID, params,
		func(ctx context.Context) (net.Conn, error) { return m.Tunnel(ctx, agentID, port) })
}

// AssistRecords says whether the recording rules record u's sessions on a
// Server, so that the question at the device can say it.
func (m *Module) AssistRecords(ctx context.Context, u platform.User, envID string) (bool, error) {
	ru, err := m.rule(ctx, &recording{launch: true, conn: assistPrefix, host: "localhost", envID: envID, userID: u.ID})
	return ru.record, err
}

// CloseAssist ends the open viewers of an assistance session on this Core.
// Another Core's end at their next live check, within seconds.
func (m *Module) CloseAssist(session, reason string) {
	m.liveMu.Lock()
	var stop []func(string)
	for _, r := range m.live {
		if r.conn == assistPrefix+session && r.stop != nil {
			stop = append(stop, r.stop)
		}
	}
	m.liveMu.Unlock()
	for _, end := range stop {
		end(reason)
	}
}

// GatewayProblem says why graphical sessions cannot open here, or "".
func (m *Module) GatewayProblem(ctx context.Context) string {
	if _, _, err := m.gateway(ctx); err != nil {
		return err.Error()
	}
	return ""
}

var errAssistWatch = errors.New("The person at the device agreed to share their screen with one person; nobody else watches it")
