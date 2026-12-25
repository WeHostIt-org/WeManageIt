package kubernetes

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/coder/websocket"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/netguard"
	"wemanageit/internal/platform"
	"wemanageit/internal/terminal"
)

// Exec: a console in a pod's container. The browser speaks the terminal
// protocol of WeManageIt's other terminals (binary input and output, JSON
// resize and exit frames); Core bridges it to the Kubernetes exec API.
// Sessions end when the browser disconnects, need the exec permission of
// the person's role in the namespace, checked when they connect, and are
// audited with their start and end.

const terminalProtocol = "wmi.terminal.v1"

var shellPath = regexp.MustCompile(`^/[A-Za-z0-9._/-]{1,100}$`)

func (m *Module) live() *platform.Registry {
	if m.Live != nil {
		return m.Live
	}
	return platform.Live
}

// impersonation is the headers that make the cluster authorize a request
// as the person, when the cluster keeps role bindings.
func (m *Module) impersonation(ctx context.Context, e environments.Environment, c *environments.TLSCredentials, a Access) (http.Header, error) {
	h := http.Header{}
	if !a.Settings.Bindings || a.username == "" {
		return h, nil
	}
	namespaces := []string{}
	if !a.Admin {
		var list struct {
			Items []struct {
				Metadata struct{ Name string } `json:"metadata"`
			} `json:"items"`
		}
		if _, err := m.get(ctx, e, c, "/api/v1/namespaces", &list); err != nil {
			return nil, err
		}
		for _, n := range list.Items {
			namespaces = append(namespaces, n.Metadata.Name)
		}
	}
	h.Set("Impersonate-User", impersonatedUser(a.username))
	for _, g := range ImpersonationGroups(a, namespaces) {
		h.Add("Impersonate-Group", g)
	}
	return h, nil
}

// execURL is the exec endpoint for a pod's container with a TTY.
func execURL(e environments.Environment, ns, pod, container string, command []string) string {
	base := strings.TrimRight(e.Endpoint, "/")
	base = "wss" + strings.TrimPrefix(strings.TrimPrefix(base, "https"), "http")
	if strings.HasPrefix(e.Endpoint, "http://") {
		base = "ws" + strings.TrimPrefix(strings.TrimRight(e.Endpoint, "/"), "http")
	}
	q := url.Values{"container": {container}, "stdin": {"true"}, "stdout": {"true"}, "tty": {"true"}}
	for _, c := range command {
		q.Add("command", c)
	}
	return base + "/api/v1/namespaces/" + ns + "/pods/" + url.PathEscape(pod) + "/exec?" + q.Encode()
}

// containerTerminals reports whether terminals in containers are enabled
// in the terminal settings.
func (m *Module) containerTerminals(ctx context.Context) bool {
	enabled := true
	_ = m.DB.QueryRow(ctx, `SELECT container_enabled FROM terminal_settings`).Scan(&enabled)
	return enabled
}

// ExecInput asks for a console; the answer is a ticket to connect with.
type ExecInput struct {
	Container string `json:"container"`
	Shell     string `json:"shell"`
	Cols      int    `json:"cols"`
	Rows      int    `json:"rows"`
}

// ExecTicket is a single-use, minute-long right to connect a console.
type ExecTicket struct {
	ID      string    `json:"id"`
	Path    string    `json:"path"`
	Expires time.Time `json:"expires"`
}

type ticket struct {
	user, env, ns, pod string
	in                 ExecInput
	expires            time.Time
}

// execChecks are the checks for opening a console, at request and again
// at connection.
func (m *Module) execChecks(w http.ResponseWriter, r *http.Request, e environments.Environment, ns string) (Access, bool) {
	a, ok := m.allow(w, r, e.ID, VerbExec, ns)
	if !ok {
		return a, false
	}
	if !m.containerTerminals(r.Context()) {
		platform.Error(w, 403, "Administrators have disabled container terminals")
		return a, false
	}
	if err := e.Security.CheckTerminal(e.Name); err != nil {
		platform.Error(w, 403, err.Error())
		return a, false
	}
	if strings.HasPrefix(e.Endpoint, "agent://") {
		platform.Error(w, 400, "Clusters connected through an agent are read-only; connect this cluster with credentials to open consoles")
		return a, false
	}
	return a, true
}

// openExec checks a console request and hands out a ticket.
func (m *Module) openExec(w http.ResponseWriter, r *http.Request) {
	e, _, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	ns, pod := r.PathValue("ns"), r.PathValue("pod")
	var in ExecInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if !dnsLabel.MatchString(ns) || !dnsName.MatchString(pod) || !dnsLabel.MatchString(in.Container) || in.Shell != "" && !shellPath.MatchString(in.Shell) {
		platform.Error(w, 400, "Name the pod and container, and a shell path such as /bin/bash")
		return
	}
	if _, ok := m.execChecks(w, r, e, ns); !ok {
		return
	}
	if m.mustRecord(w, r, e.ID) {
		return
	}
	t := ticket{user: platform.CurrentUser(r).ID, env: e.ID, ns: ns, pod: pod, in: in, expires: m.now().Add(time.Minute)}
	id := strings.ReplaceAll(platform.ID()+platform.ID(), "-", "")
	m.tickets.Store(id, t)
	// Old tickets go.
	m.tickets.Range(func(k, v any) bool {
		if v.(ticket).expires.Before(m.now()) {
			m.tickets.Delete(k)
		}
		return true
	})
	platform.JSON(w, 201, ExecTicket{ID: id, Path: "/api/environments/" + e.ID + "/kubernetes/exec/" + id, Expires: t.expires})
}

// exec connects a console with a ticket.
func (m *Module) exec(w http.ResponseWriter, r *http.Request) {
	e, c, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	if err := platform.WebSocketOrigin(r, m.Secure); err != nil {
		platform.Error(w, 403, err.Error())
		return
	}
	if !strings.Contains(r.Header.Get("Sec-WebSocket-Protocol"), terminalProtocol) {
		platform.Error(w, 400, "Request the "+terminalProtocol+" WebSocket subprotocol")
		return
	}
	v, found := m.tickets.LoadAndDelete(r.PathValue("ticket"))
	t, _ := v.(ticket)
	if !found || t.user != platform.CurrentUser(r).ID || t.env != e.ID || t.expires.Before(m.now()) {
		platform.Error(w, 404, "This console ticket is unknown, used or expired; open the console again")
		return
	}
	ns, pod, container, shell := t.ns, t.pod, t.in.Container, t.in.Shell
	a, ok := m.execChecks(w, r, e, ns)
	if !ok {
		return
	}
	cfg, err := TLSConfig(c)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	header, err := m.impersonation(r.Context(), e, c, a)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	if c != nil && c.Token != "" {
		header.Set("Authorization", "Bearer "+c.Token)
	}
	command := []string{"/bin/sh", "-c", "if command -v bash >/dev/null 2>&1; then exec bash; else exec sh; fi"}
	if shell != "" {
		command = []string{shell}
	}
	browser, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{terminalProtocol}})
	if err != nil {
		return
	}
	defer browser.CloseNow()
	browser.SetReadLimit(1 << 20)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sendControl := func(ctl terminal.Control) {
		b, _ := json.Marshal(ctl)
		wctx, stop := context.WithTimeout(ctx, 10*time.Second)
		_ = browser.Write(wctx, websocket.MessageText, b)
		stop()
	}
	details := map[string]any{"namespace": ns, "pod": pod, "container": container, "shell": firstOf(shell, "auto"), "impersonated": header.Get("Impersonate-User") != ""}
	dialCtx, stopDial := context.WithTimeout(ctx, 30*time.Second)
	session, err := terminal.KubeExec(dialCtx, &http.Client{Transport: netguard.Transport(&http.Transport{TLSClientConfig: cfg})}, execURL(e, ns, pod, container, command), header)
	stopDial()
	if err != nil {
		details["error"] = err.Error()
		m.execAudit(r, e.ID, "failure", details)
		sendControl(terminal.Control{Type: "error", Message: err.Error()})
		browser.Close(websocket.StatusInternalError, truncate(err.Error(), 100))
		return
	}
	defer session.Close()
	m.execAudit(r, e.ID, "success", details)
	started := time.Now()
	// The console ends when the person loses the access that opened it:
	// re-checked as it was at connection, from their own role (the check
	// runs without the request's delegation).
	u := platform.CurrentUser(r)
	if d, ok := platform.DelegationFrom(r.Context()); ok {
		u.Role = d.Role
	}
	forget := m.live().Add(platform.LiveSocket{Kind: "kubernetes-exec", UserID: u.ID, Grant: platform.LiveGrant(r),
		Check: func(ctx context.Context) error {
			if !m.containerTerminals(ctx) {
				return errors.New("Administrators have disabled container terminals")
			}
			now, _, err := m.Environments.Get(ctx, e.ID)
			if err != nil {
				return errors.New("The cluster is no longer available")
			}
			if err := now.Security.CheckTerminal(now.Name); err != nil {
				return err
			}
			if !m.AccessFor(ctx, u, e.ID).Can(VerbExec, ns) {
				return errors.New("Your role no longer allows running commands in namespace " + ns)
			}
			return nil
		},
		Close: func(reason string) {
			browser.Close(websocket.StatusPolicyViolation, platform.CloseReason(reason))
			cancel()
		}})
	defer forget()
	if t.in.Cols > 0 {
		_ = session.Resize(terminal.Size(t.in.Cols, t.in.Rows))
	}
	go func() {
		defer cancel()
		for {
			kind, data, err := browser.Read(ctx)
			if err != nil {
				return
			}
			if kind == websocket.MessageBinary {
				if _, err := session.Write(data); err != nil {
					return
				}
				continue
			}
			var ctl terminal.Control
			if json.Unmarshal(data, &ctl) == nil && ctl.Type == "resize" {
				_ = session.Resize(terminal.Size(ctl.Cols, ctl.Rows))
			}
		}
	}()
	out := make(chan []byte, 64)
	go func() {
		defer close(out)
		buf := make([]byte, 32<<10)
		for {
			n, err := session.Read(buf)
			if n > 0 {
				select {
				case out <- append([]byte(nil), buf[:n]...):
				case <-ctx.Done():
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	ping := time.NewTicker(30 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			m.execEnd(e.ID, a, details, started, -1)
			return
		case <-ping.C:
			pctx, stop := context.WithTimeout(ctx, 15*time.Second)
			err := browser.Ping(pctx)
			stop()
			if err != nil {
				m.execEnd(e.ID, a, details, started, -1)
				return
			}
		case chunk, ok := <-out:
			if !ok {
				code := session.ExitCode()
				sendControl(terminal.Control{Type: "exit", Code: &code})
				browser.Close(websocket.StatusNormalClosure, "")
				m.execEnd(e.ID, a, details, started, code)
				return
			}
			wctx, stop := context.WithTimeout(ctx, 30*time.Second)
			err := browser.Write(wctx, websocket.MessageBinary, chunk)
			stop()
			if err != nil {
				m.execEnd(e.ID, a, details, started, -1)
				return
			}
		}
	}
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func (m *Module) execAudit(r *http.Request, env, outcome string, details map[string]any) {
	m.auditOutcome(r, "kubernetes.exec", env, outcome, details)
}

func (m *Module) execEnd(env string, a Access, details map[string]any, started time.Time, code int) {
	d := map[string]any{}
	for k, v := range details {
		d[k] = v
	}
	d["seconds"], d["exitCode"] = int(time.Since(started).Seconds()), code
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: a.username, ActorID: a.userID, Action: "kubernetes.exec.end", Resource: env, Outcome: "success", Category: "execution", Details: d})
}

// mustRecord refuses a way in that cannot be recorded when everything on
// the Server must be (docs/REMOTE-ACCESS.md, "What recording covers").
func (m *Module) mustRecord(w http.ResponseWriter, r *http.Request, environmentID string) bool {
	// The access policies of the Server's own connection apply too, and a
	// way in that cannot keep their controls is refused (Remote Access).
	if m.WayIn != nil {
		if err := m.WayIn(r, environmentID); err != nil {
			platform.Error(w, 403, err.Error())
			return true
		}
	}
	if m.RecordingRequired == nil {
		return false
	}
	required, err := m.RecordingRequired(r.Context(), environmentID)
	if err != nil {
		platform.Error(w, 500, "Could not check the recording rules")
		return true
	}
	if required {
		platform.Error(w, 403, "Every session on this Server must be recorded, and this one cannot be. Open a terminal instead.")
		return true
	}
	return false
}
