package agent

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// Remote assistance (docs/DEVICES.md): somebody at Core sees, or uses, the
// screen of the person at this computer, after that person said yes on this
// screen. The agent asks; Core cannot skip the question, and a missing
// answer is a no. While it lasts a window on the screen says so, and
// closing that window, or anything happening to it, ends the sharing. The
// screen is served on the loopback with a password made for this session,
// and the agent opens a tunnel to that port for Core only while it runs.
//
// It needs -remote-assistance, systemd, x11vnc, and zenity or kdialog, and
// an X11 session: Wayland gives no program another's screen.

// assistRefusal is an answer other than ok.
type assistRefusal struct{ state, code, message string }

func (r *assistRefusal) Error() string { return r.message }

func assistNo(code, message string) error {
	return &assistRefusal{agentprotocol.DeviceRefused, code, message}
}

func assistCannot(code, message string) error {
	return &assistRefusal{agentprotocol.DeviceUnsupported, code, message}
}

// assistState is the one session this computer may have.
type assistState struct {
	mu      sync.Mutex
	asking  bool
	current agentprotocol.DeviceAssistState
	end     func(why string)
	// tunnels are Core's ways to the screen, closed with the session.
	tunnels []io.Closer
}

// These are replaced in tests.
var (
	assistLook = exec.LookPath
	// assistCommand runs argv as a user of a session, in a transient unit
	// of systemd's, outside the agent's sandbox and stopped whole.
	assistCommand = func(ctx context.Context, systemdRun, unit string, uid int, env []string, limit time.Duration, argv []string) *exec.Cmd {
		args := []string{"--unit=" + unit, "--description=WeManageIt Remote Assistance", "--quiet", "--collect", "--pipe", "--wait", "--service-type=exec",
			"--uid=" + strconv.Itoa(uid), "-p", "RuntimeMaxSec=" + strconv.Itoa(int(limit/time.Second)), "-p", "KillMode=control-group", "-p", "TimeoutStopSec=5s", "-p", "NoNewPrivileges=yes"}
		for _, e := range env {
			args = append(args, "--setenv="+e)
		}
		return exec.CommandContext(ctx, systemdRun, append(append(args, "--"), argv...)...)
	}
	assistOwn = func(file string, uid int) error { return os.Chown(file, uid, -1) }
	// assistSettle is how long the window that shows the session must stay
	// before anything is shared.
	assistSettle = 1500 * time.Millisecond
	// assistListen is how long the screen may take to be served.
	assistListen = 20 * time.Second
)

const assistUnits = "wemanageit-assist-"

// assistReady says why this computer cannot be assisted at all, or nil.
func (c *Client) assistReady(context.Context) error {
	switch {
	case !c.config.RemoteAssistance:
		return assistNo("off", "Remote assistance is off on this computer. Restart the agent with -remote-assistance")
	case c.config.Kubernetes || c.inContainer || (agentprotocol.Container != "" && agentprotocol.Container != "none"):
		return assistNo("container", "Remote assistance needs the agent installed as the system service")
	case c.config.HostRoot != "/":
		return assistNo("host-root", "Remote assistance needs the agent to read the host. Start it with -host-root=/")
	}
	c.mu.RLock()
	pinned := c.identity.TaskKey != ""
	c.mu.RUnlock()
	if !pinned {
		return assistNo("unsigned", "Remote assistance needs work signed by Core, and this agent has no task key pinned. Enrol it again")
	}
	if hostScriptSystemd() == "" {
		return assistCannot("systemd", "Remote assistance needs systemd")
	}
	if _, err := assistLook("x11vnc"); err != nil {
		return assistCannot("x11vnc", "Install x11vnc on this computer to share its screen")
	}
	if _, _, err := assistDialog(); err != nil {
		return err
	}
	return nil
}

// assistDialog finds the program that asks, and which one it is.
func assistDialog() (path, kind string, err error) {
	for _, name := range []string{"zenity", "kdialog"} {
		if p, err := assistLook(name); err == nil {
			return p, name, nil
		}
	}
	return "", "", assistCannot("dialog", "Install zenity or kdialog on this computer, so the agent can ask the person at it")
}

func (c *Client) assistDo(ctx context.Context, in agentprotocol.DeviceRequest) (agentprotocol.DeviceAssistState, error) {
	var ref struct {
		ID string `json:"id"`
	}
	switch in.Command {
	case agentprotocol.DeviceAssistRead, agentprotocol.DeviceAssistStop:
		if json.Unmarshal(in.Arguments, &ref) != nil || ref.ID == "" {
			return agentprotocol.DeviceAssistState{}, errors.New("Name the session")
		}
		c.assist.mu.Lock()
		cur, end := c.assist.current, c.assist.end
		c.assist.mu.Unlock()
		if cur.ID != ref.ID {
			return agentprotocol.DeviceAssistState{ID: ref.ID, Ended: "unknown"}, nil
		}
		if in.Command == agentprotocol.DeviceAssistStop && end != nil {
			end("requested")
			c.assist.mu.Lock()
			cur = c.assist.current
			c.assist.mu.Unlock()
		}
		// The password was told once.
		cur.Password = ""
		return cur, nil
	}
	var ask agentprotocol.DeviceAssist
	if json.Unmarshal(in.Arguments, &ask) != nil || !ask.Valid() {
		return agentprotocol.DeviceAssistState{}, errors.New("The request for assistance is not valid")
	}
	if err := c.assistReady(ctx); err != nil {
		return agentprotocol.DeviceAssistState{}, err
	}
	return c.assistStart(ctx, ask)
}

// plainText is one line of text a dialog shows as it is: no markup, no
// control or invisible characters that could disguise who asks.
func plainText(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		switch {
		case r == '<' || r == '>' || r == '&' || r == '\\':
			return -1
		case unicode.IsSpace(r):
			return ' '
		case !unicode.IsPrint(r):
			return -1
		}
		return r
	}, s))
}

// assistQuestion is the command that asks. Text is an argument of its own,
// never part of a command line a shell reads.
func assistQuestion(path, kind string, ask agentprotocol.DeviceAssist) []string {
	what := "see your screen"
	if ask.Control {
		what = "see your screen and use your mouse and keyboard"
	}
	text := fmt.Sprintf("%s asks to %s for up to %d minutes.\n\nReason: %s\n\n", plainText(ask.Requester), what, ask.Minutes, plainText(ask.Reason))
	if ask.Recorded {
		text += "The session is recorded.\n\n"
	}
	text += "Close anything private first. You can stop at any time."
	if kind == "kdialog" {
		return []string{path, "--title", "Remote Assistance", "--yes-label", "Share My Screen", "--no-label", "Decline", "--warningyesno", text}
	}
	return []string{path, "--question", "--no-markup", "--default-cancel", "--width=460", "--title=Remote Assistance", "--ok-label=Share My Screen", "--cancel-label=Decline",
		"--timeout=" + strconv.Itoa(ask.ConsentSeconds), "--text=" + text}
}

// assistNotice is the window that stays while the screen is shared.
func assistNotice(path, kind string, ask agentprotocol.DeviceAssist, until time.Time) []string {
	what := "sees your screen"
	if ask.Control {
		what = "sees your screen and can use your mouse and keyboard"
	}
	text := fmt.Sprintf("%s %s until %s.\n\nClose this window to stop sharing.", plainText(ask.Requester), what, until.Local().Format("15:04"))
	if ask.Recorded {
		text = fmt.Sprintf("%s %s until %s. The session is recorded.\n\nClose this window to stop sharing.", plainText(ask.Requester), what, until.Local().Format("15:04"))
	}
	if kind == "kdialog" {
		return []string{path, "--title", "Your Screen Is Shared", "--msgbox", text}
	}
	return []string{path, "--info", "--no-markup", "--width=460", "--title=Your Screen Is Shared", "--ok-label=Stop Sharing", "--text=" + text}
}

// assistScreen is the command that serves the screen, on the loopback only.
// It reads no settings of the user's, runs no other program, passes no
// clipboard. The agent deletes the password file once the screen is served.
func assistScreen(path string, port int, passwords string, seat *seat, control bool) []string {
	argv := []string{path, "-norc", "-display", seat.display, "-localhost", "-no6", "-rfbport", strconv.Itoa(port), "-passwdfile", passwords,
		"-forever", "-nevershared", "-noremote", "-nocmds", "-safer", "-nosel", "-nobell", "-quiet"}
	if seat.authority != "" {
		argv = append(argv, "-auth", seat.authority)
	}
	if !control {
		argv = append(argv, "-viewonly")
	}
	return argv
}

// seat is the graphical session of the person at the computer, and what a
// program needs to show on it.
type seat struct {
	loginSession
	display, authority string
	env                []string
}

var displayName = regexp.MustCompile(`^:[0-9]{1,4}(\.[0-9]{1,2})?$`)

func (c *Client) seat(ctx context.Context) (*seat, error) {
	list, err := c.loginSessions(ctx)
	if err != nil {
		return nil, err
	}
	for _, s := range list {
		if !s.Active || s.Remote || !s.graphical() {
			continue
		}
		if s.Type != "x11" {
			return nil, assistCannot("wayland", "The person at the computer uses Wayland, which does not let the agent share the screen. They can sign in with an X11 session")
		}
		out := &seat{loginSession: s, display: s.Display}
		c.seatEnvironment(out)
		if !displayName.MatchString(out.display) {
			return nil, errors.New("The screen of the person at the computer was not found")
		}
		out.env = append([]string{"DISPLAY=" + out.display, "LANG=C.UTF-8"}, out.env...)
		if out.authority != "" {
			out.env = append(out.env, "XAUTHORITY="+out.authority)
		}
		return out, nil
	}
	return nil, assistNo("nobody", "Nobody is at the computer: no one is signed in to its desktop")
}

// seatEnvironment finds the display's authority file and the session's bus
// in a program of the same user on the same display. The values are the
// user's own and are only used by programs run as that user.
func (c *Client) seatEnvironment(s *seat) {
	entries, _ := os.ReadDir(c.proc())
	for _, e := range entries {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		if !processOf(c.proc(e.Name(), "status"), s.UID) {
			continue
		}
		f, err := os.Open(c.proc(e.Name(), "environ"))
		if err != nil {
			continue
		}
		b, _ := io.ReadAll(io.LimitReader(f, 256<<10))
		f.Close()
		v := map[string]string{}
		for _, kv := range strings.Split(string(b), "\x00") {
			if k, x, ok := strings.Cut(kv, "="); ok && len(x) < 512 && !strings.ContainsFunc(x, unicode.IsControl) {
				v[k] = x
			}
		}
		if v["DISPLAY"] == "" || s.display != "" && screenless(v["DISPLAY"]) != screenless(s.display) {
			continue
		}
		if s.display == "" {
			s.display = v["DISPLAY"]
		}
		if s.authority == "" && filepath.IsAbs(v["XAUTHORITY"]) {
			s.authority = v["XAUTHORITY"]
		}
		if len(s.env) == 0 && v["DBUS_SESSION_BUS_ADDRESS"] != "" {
			s.env = append(s.env, "DBUS_SESSION_BUS_ADDRESS="+v["DBUS_SESSION_BUS_ADDRESS"])
		}
		if s.authority != "" && len(s.env) > 0 {
			return
		}
	}
}

// screenless is a display without its screen: :0.0 is :0.
func screenless(display string) string {
	d, _, _ := strings.Cut(display, ".")
	return d
}

func processOf(status string, uid int) bool {
	for _, line := range fileLines(status) {
		if f := strings.Fields(line); len(f) > 1 && f[0] == "Uid:" {
			return f[1] == strconv.Itoa(uid)
		}
	}
	return false
}

func (c *Client) assistStart(ctx context.Context, ask agentprotocol.DeviceAssist) (agentprotocol.DeviceAssistState, error) {
	none := agentprotocol.DeviceAssistState{}
	c.assist.mu.Lock()
	if c.assist.asking || c.assist.current.Active {
		c.assist.mu.Unlock()
		return none, assistNo("busy", "The screen is already shared, or the person is being asked")
	}
	c.assist.asking = true
	c.assist.mu.Unlock()
	defer func() {
		c.assist.mu.Lock()
		c.assist.asking = false
		c.assist.mu.Unlock()
	}()
	at, err := c.seat(ctx)
	if err != nil {
		return none, err
	}
	dialog, kind, err := assistDialog()
	if err != nil {
		return none, err
	}
	screen, err := assistLook("x11vnc")
	if err != nil {
		return none, assistCannot("x11vnc", "Install x11vnc on this computer to share its screen")
	}
	systemdRun := hostScriptSystemd()
	unit := assistUnits + strings.ReplaceAll(ask.ID, "-", "")

	// The question. Only a clean yes counts: an error, a time-out or a
	// closed window does not.
	wait := time.Duration(ask.ConsentSeconds) * time.Second
	qctx, cancel := context.WithTimeout(ctx, wait)
	q := assistCommand(qctx, systemdRun, unit+"-ask", at.UID, at.env, wait+5*time.Second, assistQuestion(dialog, kind, ask))
	platform.IsolateCommand(q)
	q.WaitDelay = 5 * time.Second
	err = q.Run()
	late := qctx.Err() != nil
	cancel()
	if err != nil {
		_ = systemctlStop(unit + "-ask.service")
		var exit *exec.ExitError
		switch {
		case ctx.Err() != nil:
			return none, errors.New("Core stopped asking")
		case late || errors.As(err, &exit) && exit.ExitCode() == 5:
			return none, assistNo("no-answer", "The person at the computer did not answer")
		case errors.As(err, &exit) && exit.ExitCode() == 1:
			return none, assistNo("declined", "The person at the computer declined")
		}
		return none, errors.New("The person at the computer could not be asked")
	}

	// The session outlives this task, up to its own end.
	limit := time.Duration(ask.Minutes) * time.Minute
	until := time.Now().Add(limit)
	life, stop := context.WithDeadline(context.Background(), until)
	fail := func(err error) (agentprotocol.DeviceAssistState, error) {
		stop()
		_ = systemctlStop(unit + "-*.service")
		return none, err
	}
	notice := assistCommand(life, systemdRun, unit+"-notice", at.UID, at.env, limit, assistNotice(dialog, kind, ask, until))
	platform.IsolateCommand(notice)
	notice.WaitDelay = 5 * time.Second
	if err := notice.Start(); err != nil {
		return fail(errors.New("The window that shows the session could not open, so nothing is shared"))
	}
	closed := make(chan struct{})
	go func() { _ = notice.Wait(); close(closed) }()
	select {
	case <-closed:
		return fail(errors.New("The window that shows the session did not stay open, so nothing is shared"))
	case <-ctx.Done():
		return fail(errors.New("Core stopped asking"))
	case <-time.After(assistSettle):
	}

	password := assistPassword()
	file, err := c.assistSecret(password, at.UID)
	if err != nil {
		return fail(errors.New("The session's password could not be written"))
	}
	defer os.Remove(file)
	port, err := freePort()
	if err != nil {
		return fail(errors.New("No port is free to share the screen on"))
	}
	server := assistCommand(life, systemdRun, unit+"-screen", at.UID, at.env, limit, assistScreen(screen, port, file, at, ask.Control))
	platform.IsolateCommand(server)
	server.WaitDelay = 5 * time.Second
	if err := server.Start(); err != nil {
		return fail(errors.New("The screen could not be shared"))
	}
	gone := make(chan struct{})
	go func() { _ = server.Wait(); close(gone) }()
	if err := assistServes(ctx, port, closed, gone); err != nil {
		return fail(err)
	}

	state := agentprotocol.DeviceAssistState{ID: ask.ID, Active: true, User: capText(at.Name), Port: port, Password: password, EndsAt: until.UTC()}
	var once sync.Once
	end := func(why string) {
		once.Do(func() {
			c.assist.mu.Lock()
			c.assist.current.Active, c.assist.current.Ended = false, why
			c.assist.current.Port, c.assist.current.Password = 0, ""
			tunnels := c.assist.tunnels
			c.assist.end, c.assist.tunnels = nil, nil
			c.assist.mu.Unlock()
			stop()
			for _, t := range tunnels {
				_ = t.Close()
			}
			if err := systemctlStop(unit + "-*.service"); err != nil {
				slog.Error("Remote assistance could not be stopped by systemd", "error", err)
			}
			slog.Info("Remote assistance ended", "session", ask.ID, "why", why)
		})
	}
	c.assist.mu.Lock()
	c.assist.current, c.assist.end = state, end
	c.assist.mu.Unlock()
	go func() {
		select {
		case <-life.Done():
			end("time")
		case <-closed:
			if life.Err() != nil {
				end("time")
			} else {
				end("stopped")
			}
		case <-gone:
			end("failed")
		}
	}()
	slog.InfoContext(ctx, "Remote assistance started", "session", ask.ID, "requester", ask.Requester, "control", ask.Control, "until", until)
	return state, nil
}

// assistServes waits until the screen answers on its port.
func assistServes(ctx context.Context, port int, closed, gone <-chan struct{}) error {
	deadline := time.Now().Add(assistListen)
	for {
		if conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), time.Second); err == nil {
			_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
			hello := make([]byte, 4)
			_, err = io.ReadFull(conn, hello)
			conn.Close()
			if err == nil && string(hello) == "RFB " {
				return nil
			}
		}
		if time.Now().After(deadline) {
			return errors.New("The screen could not be shared in time")
		}
		select {
		case <-closed:
			return assistNo("declined", "The person at the computer stopped it")
		case <-gone:
			return errors.New("The screen could not be shared")
		case <-ctx.Done():
			return errors.New("Core stopped asking")
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// assistPassword is eight random characters: all that VNC compares.
func assistPassword() string {
	const letters = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"
	out := make([]byte, 0, 8)
	b := make([]byte, 1)
	for len(out) < 8 {
		_, _ = rand.Read(b)
		// Without favouring the first letters.
		if int(b[0]) < 256/len(letters)*len(letters) {
			out = append(out, letters[int(b[0])%len(letters)])
		}
	}
	return string(out)
}

// assistSecret writes the password where only the session's user reads it.
func (c *Client) assistSecret(password string, uid int) (string, error) {
	dir := c.hostScriptDir()
	if err := os.MkdirAll(dir, 0o711); err != nil {
		return "", err
	}
	if err := os.Chmod(dir, 0o711); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, "assist-*")
	if err != nil {
		return "", err
	}
	name := f.Name()
	err = f.Chmod(0o600)
	if err == nil {
		err = assistOwn(name, uid)
	}
	if err == nil {
		_, err = f.WriteString(password + "\n")
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(name)
		return "", err
	}
	return name, nil
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// assistTunnel says whether port is the shared screen's now, and keeps the
// tunnel to it so that it ends with the session.
func (c *Client) assistTunnel(port int, open func() (io.Closer, error)) (io.Closer, bool, error) {
	c.assist.mu.Lock()
	defer c.assist.mu.Unlock()
	if !c.assist.current.Active || c.assist.current.Port != port || port == 0 {
		return nil, false, nil
	}
	t, err := open()
	if err == nil {
		c.assist.tunnels = append(c.assist.tunnels, t)
	}
	return t, true, err
}

// assistStop ends a session when the agent stops, and at the start what an
// agent that was killed left behind.
func (c *Client) assistStop() {
	c.assist.mu.Lock()
	end := c.assist.end
	c.assist.mu.Unlock()
	if end != nil {
		end("failed")
	}
}
