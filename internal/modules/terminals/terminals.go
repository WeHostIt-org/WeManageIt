// Package terminals provides persistent browser and API terminals: host
// shells on agent-managed servers and exec sessions in containers.
// Sessions live in Core's memory, keep a scrollback buffer, survive browser
// disconnects and can be attached by several administrators at once.
package terminals

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
	"wemanageit/internal/terminal"
)

const (
	scrollback     = 256 << 10
	maxSessions    = 32
	maxPerServer   = 8
	maxAttachments = 64
	maxPerSession  = 8
	// Exited sessions stay listed briefly so their final output can be read.
	exitedRetention = 10 * time.Minute
)

type Settings struct {
	ServerEnabled    bool   `json:"serverEnabled"`
	ContainerEnabled bool   `json:"containerEnabled"`
	DefaultShell     string `json:"defaultShell"`
	IdleMinutes      int    `json:"idleMinutes"`
}

// Info describes a terminal session.
type Info struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	EnvironmentID string `json:"environmentId"`
	Environment   string `json:"environment"`
	Target        string `json:"target"`
	Container     string `json:"container,omitempty"`
	Shell         string `json:"shell"`
	// Via is "teleport" for a Server terminal through Teleport's proxy,
	// as Login (the Unix login), connecting As user or wemanageit.
	// Without Via, Login is the Unix login of an SSH Login terminal
	// (step-ca add-on).
	Via   string `json:"via,omitempty"`
	Login string `json:"login,omitempty"`
	As    string `json:"as,omitempty"`
	// TeleportSession is Teleport's session ID once its audit log names
	// it, for the recording in Teleport.
	TeleportSession string `json:"teleportSession,omitempty"`
	// ConnectionID is the Remote Access connection the terminal was
	// launched from, if any.
	ConnectionID string `json:"connectionId,omitempty"`
	// Graphical is "rdp" or "vnc" for a graphical session: the browser
	// draws it from Guacamole instructions instead of terminal output.
	Graphical string `json:"graphical,omitempty"`
	// Service is "files" for an SFTP file browser or "forward" for a port
	// forward (Remote Access RA5): a session with no terminal to attach to,
	// whose output is its activity log.
	Service string `json:"service,omitempty"`
	// Typists are the people its owner lets type in it (shared typing).
	Typists []Typist `json:"typists,omitempty"`
	// Recorded says the session is being recorded (Remote Access), so
	// everyone in it can see that.
	Recorded bool   `json:"recorded,omitempty"`
	Owner    string `json:"owner"`
	// OwnerID is the owner's user ID, which permissions compare (a
	// username can be renamed and reused).
	OwnerID      string    `json:"ownerId"`
	State        string    `json:"state"`
	ExitCode     *int      `json:"exitCode"`
	Attached     int       `json:"attached"`
	CreatedAt    time.Time `json:"createdAt"`
	LastActivity time.Time `json:"lastActivity"`
	// elsewhere marks a Remote Access launch that logs in to another host
	// through the server (a jump): see reaches.
	elsewhere bool
}

// reaches reports whether r may list or use the terminal i. A terminal
// that reaches another host through its server is its owner's and real
// administrators' only (their own role, not one a permission raised): the
// attach right on the server does not reach the hosts behind it.
func reaches(r *http.Request, i Info) bool {
	if !i.elsewhere {
		return true
	}
	u := platform.CurrentUser(r)
	_, raised := platform.DelegationFrom(r.Context())
	return i.OwnerID == u.ID || u.Role == "admin" && !raised
}

// findFor is find for a request: a terminal r may not reach is not found.
func (m *Module) findFor(r *http.Request, id string) *session {
	s := m.find(id)
	if s == nil {
		return nil
	}
	s.mu.Lock()
	ok := reaches(r, s.info)
	s.mu.Unlock()
	if !ok {
		return nil
	}
	return s
}

type Input struct {
	Name          string `json:"name"`
	EnvironmentID string `json:"environmentId"`
	Target        string `json:"target"`
	Container     string `json:"container"`
	Shell         string `json:"shell"`
	// Via "teleport" opens a Server terminal through Teleport as Login,
	// connecting As the signed-in user (default) or wemanageit. Without
	// Via, Login opens a server terminal as an SSH Login: Core logs in to
	// the server's sshd as this Unix login with a short-lived certificate.
	Via   string `json:"via"`
	Login string `json:"login"`
	As    string `json:"as"`
	Cols  int    `json:"cols"`
	Rows  int    `json:"rows"`
	// ConnectionID launches a Remote Access connection: environmentId must
	// be the connection's server (its bastion for a host on the server's
	// network) and target server. The person needs Connect access to the
	// connection on top of everything a Server terminal there needs.
	ConnectionID string `json:"connectionId"`
	// Width and Height are, for an RDP or VNC connection, the desktop size
	// the browser asks for in pixels.
	Width  int `json:"width"`
	Height int `json:"height"`
}

// RemoteTarget is a Remote Access connection resolved for a launch. Host
// is empty for the server itself; otherwise the terminal is an SSH login
// to Host:Port through the server's agent, with the connection's
// Credential.
type RemoteTarget struct {
	ID, Name, EnvironmentID string
	Protocol                string
	Host                    string
	Port                    int
	// Login is an SSH Login (step-ca add-on) on the server itself.
	Login string
	// User is the user a login to Host used (its Credential's), once known.
	User string
	// Workspace and Credential name the SSH Credential a login to Host
	// uses, for the live check; never sent to a browser.
	Workspace, Credential string
	// Secrets are the Credential's values a login to Host used, for the
	// recording to mask; never sent anywhere.
	Secrets []string
	// From the access policies that apply (Remote Access RA3): StepUp asks
	// for a recent sign-in before the launch; RecordingRequired refuses a
	// session that cannot be recorded; MaxDuration and IdleTimeout end the
	// session (0 is no limit); Until is when the access request that let
	// the person in ends (zero for standing access); Grant names that
	// request and Policies the policies, for the audit trail.
	StepUp                   bool
	RecordingRequired        bool
	MaxDuration, IdleTimeout time.Duration
	Until                    time.Time
	Grant                    string
	Policies                 []string
	// Standing: the person's own Connect access let them in (not their
	// role or an access request), so access reviews count it as a use.
	Standing bool
	// For graphical sessions (RDP and VNC, Remote Access RA4): the rights
	// the policies give beyond seeing and using the desktop, all off
	// unless a policy allows them, and the size the browser asked for in
	// pixels.
	Clipboard            bool
	ClipboardKB          int
	FileTransfer         bool
	TransferMB           int
	Audio, Drive, Resize bool
	Width, Height        int
	// VNCWithoutCredential: the policies let a VNC desktop without a
	// Credential open.
	VNCWithoutCredential bool
	// RA5: SharedTyping lets the owner choose others who may type in the
	// session; Commands is the command policy for terminal lines;
	// BlockedExtensions and ScanDownloads apply to file transfers (SFTP).
	SharedTyping      bool
	Commands          []CommandRule
	BlockedExtensions []string
	ScanDownloads     bool
}

// Service is the kind of service session a protocol opens ("files" for
// SFTP, "forward" for a port forward), or "" for a terminal or desktop.
func Service(protocol string) string {
	switch protocol {
	case "sftp":
		return "files"
	case "tcp":
		return "forward"
	}
	return ""
}

// Graphical reports whether a protocol opens a graphical session (RDP or
// VNC through the gateway) rather than a terminal.
func Graphical(protocol string) bool { return protocol == "rdp" || protocol == "vnc" }

// narrower reports whether now gives fewer graphical rights than was.
func narrower(now, was RemoteTarget) bool {
	return was.Clipboard && (!now.Clipboard || now.ClipboardKB < was.ClipboardKB) ||
		was.FileTransfer && (!now.FileTransfer || now.TransferMB < was.TransferMB) ||
		was.Audio && !now.Audio || was.Drive && !now.Drive || was.Resize && !now.Resize
}

// Recorder tracks Remote Access sessions and records terminals
// (remote.Module, docs/REMOTE-ACCESS.md "Recording").
type Recorder interface {
	// Begin starts tracking a terminal before its backend opens. It
	// returns nil for a terminal it neither tracks nor records, and an
	// error (a *RemoteError for its status) to refuse the terminal, such
	// as one that must be recorded and cannot be.
	Begin(r *http.Request, start RecordingStart) (Recording, error)
}

// RecordingStart describes a terminal about to open.
type RecordingStart struct {
	Info Info
	// Remote is the connection it was launched from, or nil.
	Remote *RemoteTarget
	// Policy is, for a terminal on a Server not opened from a connection,
	// the controls of the access policies of the Server's own connection
	// (ServerPolicy), or nil when none applies.
	Policy     *RemoteTarget
	Cols, Rows int
	// Stop ends the terminal, with the reason; a recording that is
	// required and fails calls it.
	Stop func(reason string)
	// Announce prints text into the terminal for everyone in it and marks
	// it recorded or not: recording that starts or stops while the session
	// runs says so.
	Announce func(text string, recorded bool)
}

// Recording receives a terminal's session as it happens. Its methods
// never block on storage.
type Recording interface {
	Recorded() bool
	// Secrets adds values the recording must never store.
	Secrets(values ...string)
	Output(p []byte)
	Input(p []byte)
	Resize(cols, rows int)
	// End finishes the session; exitCode is -1 when unknown.
	End(exitCode int, reason string)
}

// WatchFeed is what a read-only watcher sees: the recent output and then
// new output, both already masked. The channel closes when the session
// ends or the watcher falls behind; stop releases the watcher.
type WatchFeed struct {
	Backlog []byte
	Output  <-chan []byte
	Stop    func()
	// Desktop is a graphical session's read-only join, in place of
	// Backlog and Output: Guacamole instructions both ways.
	Desktop io.ReadWriteCloser
}

// Notice is written at the start of a recorded terminal, so everyone in
// it, in the browser, the CLI or the desktop app, sees it is recorded.
const Notice = "\x1b[2m[This session is recorded]\x1b[0m\r\n"

// RemoteError is a launch the catalogue refused, with its HTTP status.
type RemoteError struct {
	Status  int
	Message string
	// Request names a connection the person may ask for access to, so a
	// refused page can offer Request Access.
	Request string
}

func (e *RemoteError) Error() string { return e.Message }

// RemoteConnections is the Remote Access catalogue (remote.Module).
type RemoteConnections interface {
	// Resolve finds a connection the person may launch (Connect access),
	// or returns a *RemoteError.
	Resolve(ctx context.Context, user platform.User, id string) (RemoteTarget, error)
	// Recheck is Resolve for the live check of an open session. An error
	// wrapping platform.ErrCheckUnavailable is a check that could not be
	// made, not a refusal.
	Recheck(ctx context.Context, user platform.User, id string) (RemoteTarget, error)
	// ServerPolicy holds a terminal on a Server not opened from a
	// connection to the access policies of the Server's own connection:
	// nil when none applies, the controls to keep, or a *RemoteError.
	ServerPolicy(ctx context.Context, user platform.User, envID string, live bool) (*RemoteTarget, error)
	// Open logs in to a connection's host through the server's agent.
	// It sets t.User to the user it logged in as.
	Open(ctx context.Context, user platform.User, t *RemoteTarget, agentID, terminalID string, cols, rows int) (terminal.Session, error)
	// MayUse checks, for a live session, that the person may still use
	// the connection's Credential, without reading it.
	MayUse(ctx context.Context, user platform.User, t RemoteTarget) error
	// Launched audits a launch (outcome success or failure).
	Launched(r *http.Request, t RemoteTarget, terminalID, outcome, reason string)
}

type Command struct {
	Command        string `json:"command"`
	TimeoutSeconds int    `json:"timeoutSeconds"`
}

type Result struct {
	Output   string `json:"output"`
	ExitCode *int   `json:"exitCode"`
	TimedOut bool   `json:"timedOut"`
}

type Module struct {
	DB           *pgxpool.Pool
	Environments *environments.Module
	// Agent opens a terminal served by an agent-managed server.
	Agent  func(ctx context.Context, id string, spec terminal.Spec) (terminal.Session, error)
	Secure bool
	// Direct opens an exec session on a socket or TLS engine; tests replace it.
	Direct func(ctx context.Context, e environments.Environment, c *environments.TLSCredentials, spec terminal.Spec) (terminal.Session, error)
	// Live holds sessions and attached sockets so they close when the
	// access that opened them goes; nil uses platform.Live.
	Live *platform.Registry
	// SSH opens SSH Login terminals (step-ca add-on); nil without it.
	SSH SSHLogins
	// StepUp asks for a recent sign-in when an SSH Login rule does.
	StepUp func(w http.ResponseWriter, r *http.Request) bool
	// Teleport opens Server terminals through Teleport (teleport module);
	// nil without it.
	Teleport TeleportTerminals
	// Remote is the Remote Access catalogue; nil without it.
	Remote RemoteConnections
	// Recorder tracks and records sessions (Remote Access); nil without it.
	Recorder Recorder
	mu       sync.Mutex
	sessions map[string]*session
	attached int
}

// SSHLogins opens SSH Login terminals (stepca.Module).
type SSHLogins interface {
	// RequireSSH reports a Server that allows only SSH Login terminals.
	RequireSSH(ctx context.Context, envID string) bool
	NeedsStepUp(ctx context.Context, user platform.User, envID, login string) bool
	Open(ctx context.Context, user platform.User, envID, agentID, login, session string, cols, rows int) (terminal.Session, error)
}

// TeleportTerminals opens Server terminals through a Teleport cluster's
// proxy (teleport.Module).
type TeleportTerminals interface {
	Open(ctx context.Context, user platform.User, envID, login, as, terminalID string, cols, rows int) (terminal.Session, error)
	// Session is the Teleport session ID of a terminal it opened, or "".
	Session(terminalID string) string
}

// serverVia is how a Server terminal reaches the Server, for the Server's
// restrictions: "teleport", "ssh" (an SSH Login) or "host" (the agent's
// own shell).
func serverVia(via, login string) string {
	switch {
	case via != "":
		return via
	case login != "":
		return "ssh"
	}
	return "host"
}

type session struct {
	mu      sync.Mutex
	info    Info
	backend terminal.Session
	scroll  []byte
	subs    map[chan []byte]bool // value: counts as an attached viewer
	exec    sync.Mutex
	// forget removes the session from the live registry.
	forget func()
	// rec receives the session for Remote Access; nil when untracked.
	rec Recording
	// reason says why the session was ended, when Core ended it.
	reason string
	// opened: a graphical session's one browser attached once.
	opened bool
	// typists are the people the owner lets type (ID to name); shared says
	// someone ever was, so the recording marks who types; lastTypist is
	// who typed last. lines follow each person's typed line for the
	// command policy, commands.
	typists    map[string]string
	shared     bool
	lastTypist string
	lines      map[string]*lineBuf
	commands   []CommandRule
	// echo follows the terminal's output line while a command policy
	// applies, so only echoed lines are judged.
	echo echoLine
	// check is an adopted terminal's own live check (see Adopt); nil for
	// terminals this module opened, which use stillAllowed.
	check func(ctx context.Context) error
}

// input passes typed input to the session's recording.
func (s *session) input(p []byte) {
	s.mu.Lock()
	rec := s.rec
	s.mu.Unlock()
	if rec != nil {
		rec.Input(p)
	}
}

func (s *session) resize(cols, rows int) {
	s.mu.Lock()
	rec := s.rec
	s.mu.Unlock()
	if rec != nil {
		rec.Resize(cols, rows)
	}
}

// External is a terminal another module opened, such as a Proxmox guest
// console, for Adopt.
type External struct {
	// Name is what the list shows; Target and Via say what it reaches
	// (such as "proxmox-guest" and "proxmox" or "proxmox-agent").
	Name, Target, Via string
	Backend           terminal.Session
	// Check ends the terminal, and its attachments, when it fails: the
	// thing it reaches is gone or no longer allowed.
	Check func(ctx context.Context) error
	// ServerID, when set, is the Server whose agent runs the terminal: its
	// Server terminal restrictions apply (terminals enabled, the Server's
	// own restrictions, SSH Login only, the per-Server limit), when it opens
	// and for as long as it runs.
	ServerID string
}

// Adopt makes a terminal another module opened a terminal session like any
// other: it lists, attaches, idles out and ends with the access that opened
// it. Only its owner and administrators in their own role reach it.
func (m *Module) Adopt(r *http.Request, x External) (Info, error) {
	if x.Backend == nil || x.Check == nil {
		return Info{}, errors.New("a terminal needs its session and its check")
	}
	u := platform.CurrentUser(r)
	now := time.Now()
	check := x.Check
	if x.ServerID != "" {
		server := m.stillAllowed(x.ServerID, "server", "host")
		if err := server(r.Context()); err != nil {
			return Info{}, &RefusedError{err.Error()}
		}
		own := x.Check
		check = func(ctx context.Context) error {
			if err := server(ctx); err != nil {
				return err
			}
			return own(ctx)
		}
	}
	id := platform.ID()
	// On a Server's agent, Remote Access applies as to a Server terminal:
	// the access policies of the Server's own connection (hours, Change
	// Calendar windows and freezes, approval), their command policy, and
	// recording. A policy's recent sign-in is asked for by the module that
	// opens the terminal (a Proxmox console always asks for one).
	var policy *RemoteTarget
	var rec Recording
	if x.ServerID != "" && m.Remote != nil {
		p, err := m.Remote.ServerPolicy(r.Context(), person(r), x.ServerID, false)
		if err != nil {
			return Info{}, refusedBy(err)
		}
		policy = p
		who, server := person(r), check
		check = func(ctx context.Context) error {
			if err := server(ctx); err != nil {
				return err
			}
			p, err := m.Remote.ServerPolicy(ctx, who, x.ServerID, true)
			if err != nil {
				return err
			}
			var rules []CommandRule
			if p != nil {
				rules = p.Commands
			}
			m.setCommands(id, rules)
			return nil
		}
	}
	if x.ServerID != "" && m.Recorder != nil {
		cols, rows := terminal.Size(0, 0)
		var err error
		rec, err = m.Recorder.Begin(r, RecordingStart{Info: Info{ID: id, Name: x.Name, Environment: x.Name, EnvironmentID: x.ServerID, Target: x.Target, Shell: "console", Via: x.Via,
			Owner: u.Username, OwnerID: u.ID, State: "starting", CreatedAt: now, LastActivity: now}, Policy: policy, Cols: cols, Rows: rows,
			Stop: func(reason string) { m.end(id, reason) }, Announce: func(text string, recorded bool) { m.announce(id, text, recorded) }})
		if err != nil {
			return Info{}, refusedBy(err)
		}
	}
	m.mu.Lock()
	total, here := 0, 0
	names := map[string]bool{}
	for _, s := range m.sessions {
		s.mu.Lock()
		if s.info.State == "running" {
			total++
			if x.ServerID != "" && s.info.EnvironmentID == x.ServerID {
				here++
			}
		}
		names[strings.ToLower(s.info.Name)] = true
		s.mu.Unlock()
	}
	if total >= maxSessions || here >= maxPerServer {
		m.mu.Unlock()
		if rec != nil {
			rec.End(-1, "Closed while starting")
		}
		return Info{}, fmt.Errorf("Close a terminal first: at most %d are open, %d per environment", maxSessions, maxPerServer)
	}
	name := x.Name
	for n := 2; names[strings.ToLower(name)]; n++ {
		name = fmt.Sprintf("%s %d", x.Name, n)
	}
	s := &session{info: Info{ID: id, Name: name, Environment: x.Name, Target: x.Target, Shell: "console", Via: x.Via, Owner: u.Username, OwnerID: u.ID,
		EnvironmentID: x.ServerID, State: "running", CreatedAt: now, LastActivity: now, elsewhere: true}, subs: map[chan []byte]bool{}, backend: x.Backend, check: check, rec: rec}
	if policy != nil {
		s.commands = policy.Commands
	}
	if rec != nil && rec.Recorded() {
		s.info.Recorded = true
		s.scroll = append(s.scroll, Notice...)
	}
	m.sessions[s.info.ID] = s
	m.mu.Unlock()
	forget := m.live().Add(platform.LiveSocket{Kind: "terminal", UserID: u.ID, Grant: platform.LiveGrant(r), Check: check,
		Close: func(string) { m.closeWhere(func(i Info) bool { return i.ID == id }) }})
	s.mu.Lock()
	s.forget = forget
	info := s.info
	s.mu.Unlock()
	go m.pump(s)
	platform.Audit(m.DB, r, "terminal.create", id, "success")
	return info, nil
}

// ServerAllowed says whether a Server's agent may open a shell for
// another module now: the same restrictions as a Server terminal.
func (m *Module) ServerAllowed(ctx context.Context, serverID string) error {
	return m.stillAllowed(serverID, "server", "host")(ctx)
}

// RefusedError is a terminal the Server's restrictions refuse.
type RefusedError struct{ Message string }

// refusedBy turns a refusal from Remote Access into a RefusedError.
func refusedBy(err error) error {
	var re *RemoteError
	if errors.As(err, &re) {
		return &RefusedError{re.Message}
	}
	return &RefusedError{"Could not check the access policies"}
}

func (e *RefusedError) Error() string { return e.Message }

func (m *Module) live() *platform.Registry {
	if m.Live != nil {
		return m.Live
	}
	return platform.Live
}

// stillAllowed is a live terminal's own check: its kind of terminal is
// still enabled and its server still allows terminals (DenyTerminals).
// via is serverVia's for a server terminal.
func (m *Module) stillAllowed(envID, target, via string) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		if target == "server" && via != "ssh" && m.SSH != nil && m.SSH.RequireSSH(ctx, envID) {
			return errors.New("This Server allows only SSH Login terminals")
		}
		if s, err := m.settings(ctx); err == nil && (target == "server" && !s.ServerEnabled || target == "container" && !s.ContainerEnabled) {
			return errors.New("Administrators have disabled " + target + " terminals")
		}
		env, _, err := m.Environments.Get(ctx, envID)
		if err != nil {
			return errors.New("The server is no longer available")
		}
		if target == "server" {
			return env.Security.CheckServerTerminal(env.Name, via)
		}
		return env.Security.CheckTerminal(env.Name)
	}
}

const schema = `CREATE TABLE IF NOT EXISTS terminal_settings(id boolean PRIMARY KEY DEFAULT true CHECK(id),
 server_enabled boolean NOT NULL DEFAULT true, container_enabled boolean NOT NULL DEFAULT true,
 default_shell text NOT NULL DEFAULT '', idle_minutes integer NOT NULL DEFAULT 480);
INSERT INTO terminal_settings(id) VALUES(true) ON CONFLICT DO NOTHING;`

func New(ctx context.Context, db *pgxpool.Pool, e *environments.Module) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.terminals.schema'))`); err != nil {
		return nil, err
	}
	if _, err = tx.Exec(ctx, schema); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &Module{DB: db, Environments: e, Direct: direct, sessions: map[string]*session{}}, nil
}

// direct attaches through the engine's HTTP API, reusing its transport
// without the client timeout that would cut the stream.
func direct(ctx context.Context, e environments.Environment, c *environments.TLSCredentials, spec terminal.Spec) (terminal.Session, error) {
	engine, err := containers.NewEngine(ctx, e, c)
	if err != nil {
		return nil, err
	}
	s, err := terminal.DockerExec(ctx, &http.Client{Transport: engine.HTTP.Transport}, engine.Base+engine.Prefix, spec)
	if err != nil {
		engine.Close()
	}
	return s, err
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/terminals", m.list)
	mux.HandleFunc("POST /api/terminals", m.create)
	mux.HandleFunc("GET /api/terminals/settings", m.readSettings)
	mux.HandleFunc("PUT /api/terminals/settings", m.saveSettings)
	mux.HandleFunc("GET /api/terminals/{id}", m.get)
	mux.HandleFunc("DELETE /api/terminals/{id}", m.remove)
	mux.HandleFunc("GET /api/terminals/{id}/attach", m.attach)
	mux.HandleFunc("POST /api/terminals/{id}/execute", m.execute)
}

func (m *Module) settings(ctx context.Context) (Settings, error) {
	var s Settings
	err := m.DB.QueryRow(ctx, `SELECT server_enabled,container_enabled,default_shell,idle_minutes FROM terminal_settings`).Scan(&s.ServerEnabled, &s.ContainerEnabled, &s.DefaultShell, &s.IdleMinutes)
	return s, err
}

var (
	shellPattern     = regexp.MustCompile(`^/?[A-Za-z0-9_.+-]+(/[A-Za-z0-9_.+-]+)*$`)
	containerPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,254}$`)
)

func validShell(s string) bool { return s == "" || (len(s) <= 128 && shellPattern.MatchString(s)) }

// command starts the chosen shell, or bash when available and sh otherwise.
func command(shell string, server bool) []string {
	if shell != "" {
		return []string{shell}
	}
	login := ""
	if server {
		login = " -l"
	}
	return []string{"/bin/sh", "-c", "if command -v bash >/dev/null 2>&1; then exec bash" + login + "; fi; exec sh" + login}
}

func (m *Module) readSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.settings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load terminal settings")
		return
	}
	platform.JSON(w, 200, s)
}

func (m *Module) saveSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Settings
	if !platform.Decode(w, r, &in) {
		return
	}
	in.DefaultShell = strings.TrimSpace(in.DefaultShell)
	if in.IdleMinutes < 5 || in.IdleMinutes > 10080 || !validShell(in.DefaultShell) {
		platform.Error(w, 400, "Use an idle timeout of 5–10080 minutes and a shell path without arguments")
		return
	}
	if _, err := m.DB.Exec(r.Context(), `UPDATE terminal_settings SET server_enabled=$1,container_enabled=$2,default_shell=$3,idle_minutes=$4`, in.ServerEnabled, in.ContainerEnabled, in.DefaultShell, in.IdleMinutes); err != nil {
		platform.Error(w, 500, "Could not save terminal settings")
		return
	}
	// Disabling a kind of terminal also closes the open ones.
	m.closeWhere(func(i Info) bool {
		// A console run by a Server's agent (ServerID) is a Server terminal.
		return ((i.Target == "server" || i.Target != "container" && i.EnvironmentID != "") && !in.ServerEnabled) || (i.Target == "container" && !in.ContainerEnabled)
	})
	platform.Audit(m.DB, r, "terminal.settings", "terminals", "success")
	platform.JSON(w, 200, in)
}

func (m *Module) snapshot() []Info {
	m.mu.Lock()
	list := make([]*session, 0, len(m.sessions))
	for _, s := range m.sessions {
		list = append(list, s)
	}
	m.mu.Unlock()
	out := make([]Info, 0, len(list))
	for _, s := range list {
		s.mu.Lock()
		out = append(out, m.withSession(s.info))
		s.mu.Unlock()
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.Before(out[j].CreatedAt) })
	return out
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	// In resource mode a person whose permissions brought them here sees
	// their own terminals and those they may attach to.
	attach := platform.Reaching(r, "execute:attach")
	me := platform.CurrentUser(r).ID
	out := []Info{}
	for _, i := range m.snapshot() {
		if i.OwnerID == me || attach("server", i.EnvironmentID) && reaches(r, i) {
			out = append(out, i)
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) find(id string) *session {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.sessions[id]
}

// Lookup names an open terminal's server and owner's user ID, for terminal
// and attach permissions.
func (m *Module) Lookup(id string) (environmentID, ownerID string, ok bool) {
	s := m.find(id)
	if s == nil {
		return "", "", false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.info.EnvironmentID, s.info.OwnerID, true
}

func (m *Module) get(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s := m.findFor(r, r.PathValue("id"))
	if s == nil {
		platform.Error(w, 404, "Terminal not found")
		return
	}
	s.mu.Lock()
	info := m.withSession(s.info)
	s.mu.Unlock()
	platform.JSON(w, 200, info)
}

// withSession adds a Teleport terminal's Teleport session ID.
func (m *Module) withSession(i Info) Info {
	if i.Via == "teleport" && i.TeleportSession == "" && m.Teleport != nil {
		i.TeleportSession = m.Teleport.Session(i.ID)
	}
	return i
}

func (m *Module) create(w http.ResponseWriter, r *http.Request) {
	var in Input
	if !platform.Decode(w, r, &in) {
		return
	}
	// Every Remote Access launch is audited, each refusal as a failure with
	// its reason. launch names the connection once it is known; detail is
	// a reason fuller than the answer.
	var launch *RemoteTarget
	detail := ""
	if in.ConnectionID = strings.TrimSpace(in.ConnectionID); in.ConnectionID != "" && m.Remote != nil {
		launch = &RemoteTarget{ID: in.ConnectionID}
		rec := &statusWriter{ResponseWriter: w}
		w = rec
		defer func() {
			if rec.status >= 400 {
				reason := detail
				if reason == "" {
					reason = rec.message()
				}
				m.Remote.Launched(r, *launch, "", "failure", reason)
			}
		}()
	}
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	in.Name, in.Shell, in.Container = strings.TrimSpace(in.Name), strings.TrimSpace(in.Shell), strings.TrimPrefix(strings.TrimSpace(in.Container), "/")
	switch {
	case in.Target != "server" && in.Target != "container":
		platform.Error(w, 400, "Choose a server or container terminal")
		return
	case in.Target == "container" && !containerPattern.MatchString(in.Container):
		platform.Error(w, 400, "Choose a container by name or ID")
		return
	case len([]rune(in.Name)) > 80 || !validShell(in.Shell):
		platform.Error(w, 400, "Use a name of up to 80 characters and a shell path without arguments")
		return
	case in.Via == "" && in.Login != "" && (in.Target != "server" || m.SSH == nil):
		platform.Error(w, 400, "SSH Logins need a server terminal and the step-ca add-on")
		return
	case in.Via != "" && in.Via != "teleport":
		platform.Error(w, 400, "Open a Server terminal through its agent or via teleport")
		return
	case in.Via == "teleport" && (in.Target != "server" || m.Teleport == nil):
		platform.Error(w, 400, "Teleport terminals need a Server terminal and a Teleport connection with Terminals on")
		return
	case in.Via == "teleport" && (in.Login == "" || in.As != "" && in.As != "user" && in.As != "wemanageit"):
		platform.Error(w, 400, "Choose a login, and connect as user or wemanageit")
		return
	}
	if in.Via == "teleport" && in.As == "" {
		in.As = "user"
	}
	// A Remote Access launch is a Server terminal on the connection's
	// server: the authorization middleware checked the Terminal permission
	// there (environmentId), so the connection must name the same server.
	var remote *RemoteTarget
	if in.ConnectionID != "" {
		if m.Remote == nil {
			platform.Error(w, 400, "Remote Access is not available")
			return
		}
		if !m.resolveRemote(w, r, &in, launch) {
			return
		}
		remote = launch
		remote.Width, remote.Height = in.Width, in.Height
		// An access policy may ask for a recent sign-in first.
		if remote.StepUp && (m.StepUp == nil || !m.StepUp(w, r)) {
			if m.StepUp == nil {
				platform.Error(w, 403, "This connection needs a recent sign-in")
			}
			return
		}
	}
	via := serverVia(in.Via, in.Login)
	if remote != nil && remote.Host != "" {
		// An SSH login to another host through the server: the server's
		// restrictions treat it as SSH, not as the agent's own shell.
		via = "ssh"
	}
	settings, err := m.settings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load terminal settings")
		return
	}
	if in.Target == "server" && !settings.ServerEnabled || in.Target == "container" && !settings.ContainerEnabled {
		platform.Error(w, 403, "Administrators have disabled "+in.Target+" terminals")
		return
	}
	env, creds, err := m.Environments.Get(r.Context(), in.EnvironmentID)
	if err != nil {
		platform.Error(w, 404, "Environment not found")
		return
	}
	check := env.Security.CheckTerminal(env.Name)
	if in.Target == "server" {
		check = env.Security.CheckServerTerminal(env.Name, via)
	}
	if check != nil {
		platform.Error(w, 403, check.Error())
		return
	}
	agentID, agent := strings.CutPrefix(env.Endpoint, "agent://")
	if in.Target == "server" && !agent && in.Via == "" {
		platform.Error(w, 400, "Server terminals need an agent-managed server; direct engine connections only support container terminals")
		return
	}
	if in.Target == "server" && via != "ssh" && m.SSH != nil && m.SSH.RequireSSH(r.Context(), env.ID) {
		platform.Error(w, 403, "This Server allows only SSH Login terminals")
		return
	}
	// Any other terminal on a Server (the Terminals page, the CLI, the
	// desktop app, API keys, container terminals) is held to the access
	// policies of the Server's own connection.
	var policy *RemoteTarget
	if remote == nil && m.Remote != nil {
		if policy, err = m.Remote.ServerPolicy(r.Context(), person(r), env.ID, false); err != nil {
			refuse(w, err)
			return
		}
		if policy != nil && policy.StepUp && (m.StepUp == nil || !m.StepUp(w, r)) {
			if m.StepUp == nil {
				platform.Error(w, 403, "This Server needs a recent sign-in")
			}
			return
		}
	}
	if in.Via == "" && in.Login != "" && m.SSH.NeedsStepUp(r.Context(), platform.CurrentUser(r), env.ID, in.Login) && (m.StepUp == nil || !m.StepUp(w, r)) {
		if m.StepUp == nil {
			platform.Error(w, 403, "This SSH Login needs a recent sign-in")
		}
		return
	}
	shell := in.Shell
	if shell == "" {
		shell = settings.DefaultShell
	}
	spec := terminal.Spec{Mode: "exec", Container: in.Container, Command: command(shell, in.Target == "server")}
	spec.Cols, spec.Rows = terminal.Size(in.Cols, in.Rows)
	if in.Target == "server" {
		spec.Mode = "shell"
	}
	if in.Name == "" && remote != nil {
		in.Name = remote.Name
	}
	if in.Name == "" {
		in.Name = env.Name
		if in.Target == "container" {
			in.Name = in.Container
		}
	}
	// Reserve a slot before starting so concurrent requests respect the limits.
	m.mu.Lock()
	total, here := 0, 0
	names := map[string]bool{}
	for _, s := range m.sessions {
		s.mu.Lock()
		if s.info.State == "running" {
			total++
			if s.info.EnvironmentID == env.ID {
				here++
			}
		}
		names[strings.ToLower(s.info.Name)] = true
		s.mu.Unlock()
	}
	if total >= maxSessions || here >= maxPerServer {
		m.mu.Unlock()
		platform.Error(w, 429, fmt.Sprintf("Close a terminal first: at most %d are open, %d per environment", maxSessions, maxPerServer))
		return
	}
	name := in.Name
	for n := 2; names[strings.ToLower(name)]; n++ {
		name = fmt.Sprintf("%s %d", in.Name, n)
	}
	now := time.Now()
	u := platform.CurrentUser(r)
	s := &session{info: Info{ID: platform.ID(), Name: name, EnvironmentID: env.ID, Environment: env.Name, Target: in.Target, Container: in.Container, Shell: shell, Via: in.Via, Login: in.Login, As: in.As, ConnectionID: in.ConnectionID, Owner: u.Username, OwnerID: u.ID, State: "starting", CreatedAt: now, LastActivity: now,
		elsewhere: remote != nil && remote.Host != ""}, subs: map[chan []byte]bool{}}
	if remote != nil && Graphical(remote.Protocol) {
		s.info.Graphical = remote.Protocol
	}
	if remote != nil {
		s.info.Service = Service(remote.Protocol)
		s.commands = remote.Commands
	} else if policy != nil {
		s.commands = policy.Commands
	}
	if s.info.Shell == "" {
		s.info.Shell = "auto"
	}
	m.sessions[s.info.ID] = s
	m.mu.Unlock()
	// Remote Access tracks the session and records it when its rules say
	// so; a terminal that must be recorded and cannot be is refused here,
	// before anything opens.
	var rec Recording
	if m.Recorder != nil {
		id := s.info.ID
		rec, err = m.Recorder.Begin(r, RecordingStart{Info: s.info, Remote: remote, Policy: policy, Cols: spec.Cols, Rows: spec.Rows,
			Stop: func(reason string) { m.end(id, reason) }, Announce: func(text string, recorded bool) { m.announce(id, text, recorded) }})
		if err != nil {
			m.mu.Lock()
			delete(m.sessions, s.info.ID)
			m.mu.Unlock()
			var re *RemoteError
			if errors.As(err, &re) {
				detail = re.Message
				refuse(w, re)
			} else {
				platform.Error(w, 500, "Could not start the session")
			}
			platform.Audit(m.DB, r, "terminal.create", env.ID, "failure")
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	var backend terminal.Session
	if remote != nil && remote.Host != "" {
		backend, err = m.Remote.Open(ctx, u, remote, agentID, s.info.ID, spec.Cols, spec.Rows)
	} else if in.Via == "teleport" {
		backend, err = m.Teleport.Open(ctx, u, env.ID, in.Login, in.As, s.info.ID, spec.Cols, spec.Rows)
	} else if in.Login != "" {
		backend, err = m.SSH.Open(ctx, u, env.ID, agentID, in.Login, s.info.ID, spec.Cols, spec.Rows)
	} else if agent {
		if m.Agent == nil {
			err = errors.New("Agent terminals are unavailable")
		} else {
			backend, err = m.Agent(ctx, agentID, spec)
		}
	} else {
		backend, err = m.Direct(ctx, env, creds, spec)
	}
	if err != nil {
		m.mu.Lock()
		delete(m.sessions, s.info.ID)
		m.mu.Unlock()
		platform.Audit(m.DB, r, "terminal.create", env.ID, "failure")
		if rec != nil {
			rec.End(-1, "Could not open")
		}
		msg := err.Error()
		if remote != nil && remote.Host != "" {
			// Why a host could not be reached (the server's network, its
			// agent's rules, the Credential) is for administrators: others
			// get a plain answer and the audit entry keeps the reason.
			detail = msg
			if !realAdmin(r) {
				msg = "Could not open the connection. An administrator can see why in the audit log."
			}
		}
		platform.Error(w, 502, msg)
		return
	}
	m.mu.Lock()
	_, kept := m.sessions[s.info.ID]
	m.mu.Unlock()
	if !kept {
		// Closed while starting, for example by disabling terminals.
		backend.Close()
		if rec != nil {
			rec.End(-1, "Closed while starting")
		}
		platform.Error(w, 409, "The terminal was closed while it was starting")
		return
	}
	if rec != nil && remote != nil {
		// Whatever the Credential holds never reaches the recording.
		rec.Secrets(remote.Secrets...)
		remote.Secrets = nil
	}
	// The shell ends when its owner loses the access that opened it, the
	// server starts denying terminals, or its agent is revoked.
	id := s.info.ID
	server := ""
	if agent && in.Via == "" {
		server = env.ID
	}
	allowed := m.stillAllowed(env.ID, in.Target, via)
	if remote == nil && m.Remote != nil {
		// The access policies of the Server's own connection, whether or not
		// one applied when it opened: one added later applies too.
		who := person(r)
		allowed = both(allowed, func(ctx context.Context) error {
			p, err := m.Remote.ServerPolicy(ctx, who, env.ID, true)
			if err != nil {
				return err
			}
			var rules []CommandRule
			if p != nil {
				rules = p.Commands
			}
			m.setCommands(id, rules)
			return nil
		})
	}
	if remote != nil {
		// A launched connection also ends when its Connect access goes,
		// when it is deleted or now reaches another host, server, login or
		// Credential, or when its owner may no longer use the Credential.
		serverCheck, launched, who := allowed, *remote, person(r)
		allowed = func(ctx context.Context) error {
			now, err := m.Remote.Recheck(ctx, who, launched.ID)
			if err != nil {
				return err
			}
			if now.EnvironmentID != launched.EnvironmentID || now.Host != launched.Host || now.Port != launched.Port || now.Login != launched.Login ||
				now.Workspace != launched.Workspace || now.Credential != launched.Credential || now.Protocol != launched.Protocol {
				return errors.New("The connection changed; open it again")
			}
			// The command policy follows the access policies as they are now,
			// and others type only while the policies still allow it.
			m.setCommands(id, now.Commands)
			if !now.SharedTyping {
				m.dropTypists(id)
			}
			if Graphical(launched.Protocol) && narrower(now, launched) {
				// The rights a graphical session opened with are fixed in
				// it: fewer rights now end it.
				return errors.New("The access policy changed what this session may do; open it again")
			}
			if err := m.Remote.MayUse(ctx, who, now); err != nil {
				return err
			}
			return serverCheck(ctx)
		}
	}
	forget := m.live().Add(platform.LiveSocket{Kind: "terminal", UserID: u.ID, Grant: platform.LiveGrant(r), Agent: server,
		Check: allowed,
		Close: func(string) { m.closeWhere(func(i Info) bool { return i.ID == id }) }})
	s.mu.Lock()
	s.backend = backend
	s.forget = forget
	s.info.State = "running"
	s.rec = rec
	if rec != nil && rec.Recorded() {
		s.info.Recorded = true
		if s.info.Graphical == "" {
			s.scroll = append(s.scroll, Notice...)
		}
	}
	info := s.info
	s.mu.Unlock()
	go m.pump(s)
	platform.Audit(m.DB, r, "terminal.create", info.ID, "success")
	if remote != nil {
		m.Remote.Launched(r, *remote, info.ID, "success", "")
	}
	platform.JSON(w, 201, info)
}

// policyCheck decides, now, whether the access policies let who keep or
// reopen a terminal: a launched connection's (connID), or the Server's own
// connection's for any other terminal. It allows everything without
// Remote Access.
func (m *Module) policyCheck(who platform.User, connID, envID string) func(ctx context.Context) error {
	return m.policy(who, connID, envID, false)
}

// policyLive is policyCheck for the live check, which may reuse a
// person's access for a few seconds across their sessions.
func (m *Module) policyLive(who platform.User, connID, envID string) func(ctx context.Context) error {
	return m.policy(who, connID, envID, true)
}

func (m *Module) policy(who platform.User, connID, envID string, live bool) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		// A terminal on neither a connection nor a Server (a console through
		// Proxmox's own API) has no access policies of its own.
		if m.Remote == nil || connID == "" && envID == "" {
			return nil
		}
		if connID != "" {
			var err error
			if live {
				_, err = m.Remote.Recheck(ctx, who, connID)
			} else {
				_, err = m.Remote.Resolve(ctx, who, connID)
			}
			return err
		}
		_, err := m.Remote.ServerPolicy(ctx, who, envID, live)
		return err
	}
}

// both runs two checks, the first first.
func both(a, b func(ctx context.Context) error) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		if err := a(ctx); err != nil {
			return err
		}
		return b(ctx)
	}
}

// refuse answers a refusal from Remote Access: a *RemoteError with its
// status (and the connection the person may ask for access to), anything
// else as a failure to check.
func refuse(w http.ResponseWriter, err error) {
	var re *RemoteError
	if !errors.As(err, &re) {
		platform.Error(w, 500, "Could not check the access policies")
		return
	}
	if re.Request != "" {
		platform.JSON(w, re.Status, map[string]string{"error": re.Message, "requestConnection": re.Request})
		return
	}
	platform.Error(w, re.Status, re.Message)
}

// resolveRemote checks a Remote Access launch and fills in from the
// connection what the terminal needs, into launch. It answers the request
// when it refuses; create audits the refusal.
func (m *Module) resolveRemote(w http.ResponseWriter, r *http.Request, in *Input, launch *RemoteTarget) bool {
	t, err := m.Remote.Resolve(r.Context(), person(r), in.ConnectionID)
	if err != nil {
		refuse(w, err)
		return false
	}
	*launch = t
	switch {
	case in.Target != "server" || in.Via != "" || in.Container != "" || in.EnvironmentID != t.EnvironmentID:
		platform.Error(w, 400, "Open a connection as a Server terminal on its own server: send its environmentId")
		return false
	case t.Host != "" && in.Login != "":
		platform.Error(w, 400, "This connection logs in with its Credential; do not send a login")
		return false
	case t.Host == "" && in.Login != "" && in.Login != t.Login:
		platform.Error(w, 400, "This connection opens with its own login; do not send another")
		return false
	case t.Host == "":
		in.Login = t.Login
	}
	if in.Login != "" && m.SSH == nil {
		platform.Error(w, 400, "SSH Logins need the step-ca add-on")
		return false
	}
	return true
}

// realAdmin is an administrator by their own role, not one a permission
// raised for this request.
func realAdmin(r *http.Request) bool {
	_, raised := platform.DelegationFrom(r.Context())
	return platform.CurrentUser(r).Role == "admin" && !raised
}

// person is the person making r with their own role: a request the
// Terminal permission raised to administrator still needs Connect access.
func person(r *http.Request) platform.User {
	u := platform.CurrentUser(r)
	if d, ok := platform.DelegationFrom(r.Context()); ok {
		u.Role = d.Role
	}
	return u
}

// statusWriter remembers the status a handler answered with.
type statusWriter struct {
	http.ResponseWriter
	status int
	body   []byte
}

func (s *statusWriter) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusWriter) Write(p []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	if s.status >= 400 && len(s.body) < 4096 {
		s.body = append(s.body, p...)
	}
	return s.ResponseWriter.Write(p)
}

// message is the error a refusal answered with, or its status text.
func (s *statusWriter) message() string {
	var e platform.ErrorBody
	if json.Unmarshal(s.body, &e) == nil && e.Error != "" {
		return e.Error
	}
	return http.StatusText(s.status)
}

// pump copies output into the scrollback and to every attached viewer. A
// viewer that falls behind is disconnected rather than slowing the terminal.
func (m *Module) pump(s *session) {
	buf := make([]byte, 32<<10)
	for {
		n, err := s.backend.Read(buf)
		if n > 0 {
			chunk := append([]byte(nil), buf[:n]...)
			s.mu.Lock()
			// A graphical session keeps no scrollback: its drawing cannot be
			// replayed to a second browser, so only one ever attaches.
			if s.info.Graphical == "" {
				s.scroll = append(s.scroll, chunk...)
				if len(s.commands) > 0 {
					s.echo.write(chunk)
				}
				if len(s.scroll) > 2*scrollback {
					s.scroll = append([]byte(nil), s.scroll[len(s.scroll)-scrollback:]...)
				}
			}
			s.info.LastActivity = time.Now()
			for ch := range s.subs {
				select {
				case ch <- chunk:
				default:
					m.unsubscribeLocked(s, ch)
				}
			}
			rec := s.rec
			s.mu.Unlock()
			if rec != nil {
				if f, ok := s.backend.(interface{ ForRecording([]byte) []byte }); ok {
					// The drawing only: no clipboard text, files or sound,
					// as the filter decided for this very chunk.
					if keep := f.ForRecording(chunk); len(keep) > 0 {
						rec.Output(keep)
					}
				} else {
					rec.Output(chunk)
				}
			}
		}
		if err != nil {
			break
		}
	}
	code := s.backend.ExitCode()
	s.backend.Close()
	s.mu.Lock()
	rec, reason := s.rec, s.reason
	s.mu.Unlock()
	if rec != nil {
		if reason == "" {
			reason = "Ended"
			if code >= 0 {
				reason = fmt.Sprintf("Exited with code %d", code)
			}
		}
		rec.End(code, reason)
	}
	s.mu.Lock()
	if s.forget != nil {
		s.forget()
	}
	s.info.State = "exited"
	if code >= 0 {
		s.info.ExitCode = &code
	}
	s.info.LastActivity = time.Now()
	for ch := range s.subs {
		m.unsubscribeLocked(s, ch)
	}
	s.mu.Unlock()
}

// subscribe returns the scrollback and a channel of new output, or a nil
// channel when the session has already ended.
func (m *Module) subscribe(s *session, viewer bool, size int) ([]byte, chan []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	snapshot := s.scroll
	if len(snapshot) > scrollback {
		snapshot = snapshot[len(snapshot)-scrollback:]
	}
	snapshot = append([]byte(nil), snapshot...)
	if s.info.State != "running" {
		return snapshot, nil
	}
	ch := make(chan []byte, size)
	s.subs[ch] = viewer
	if viewer {
		s.info.Attached++
		s.info.LastActivity = time.Now()
	}
	return snapshot, ch
}

func (m *Module) unsubscribe(s *session, ch chan []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m.unsubscribeLocked(s, ch)
}

func (m *Module) unsubscribeLocked(s *session, ch chan []byte) {
	viewer, ok := s.subs[ch]
	if !ok {
		return
	}
	delete(s.subs, ch)
	close(ch)
	if viewer {
		s.info.Attached--
		s.info.LastActivity = time.Now()
	}
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	id := r.PathValue("id")
	if m.findFor(r, id) == nil {
		platform.Error(w, 404, "Terminal not found")
		return
	}
	m.mu.Lock()
	s := m.sessions[id]
	delete(m.sessions, id)
	m.mu.Unlock()
	if s == nil {
		platform.Error(w, 404, "Terminal not found")
		return
	}
	closeSession(s)
	platform.Audit(m.DB, r, "terminal.close", id, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func closeSession(s *session) {
	s.mu.Lock()
	backend, forget := s.backend, s.forget
	s.mu.Unlock()
	if forget != nil {
		forget()
	}
	if backend != nil {
		backend.Close()
	}
}

func (m *Module) closeWhere(match func(Info) bool) {
	m.mu.Lock()
	var closing []*session
	for id, s := range m.sessions {
		s.mu.Lock()
		if match(s.info) {
			closing = append(closing, s)
			delete(m.sessions, id)
		}
		s.mu.Unlock()
	}
	m.mu.Unlock()
	for _, s := range closing {
		closeSession(s)
	}
}

// Run closes idle sessions nobody is attached to and forgets ended ones,
// and re-checks live sockets' access every 30 seconds.
func (m *Module) Run(ctx context.Context) {
	go m.live().Run(ctx, 30*time.Second)
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.Reap(ctx, time.Now())
		}
	}
}

// Reap applies the idle timeout and exited-session retention at now.
func (m *Module) Reap(ctx context.Context, now time.Time) {
	settings, err := m.settings(ctx)
	if err != nil {
		return
	}
	idle := time.Duration(settings.IdleMinutes) * time.Minute
	m.closeWhere(func(i Info) bool {
		quiet := now.Sub(i.LastActivity)
		return i.Attached == 0 && ((i.State == "running" && quiet > idle) || (i.State == "exited" && quiet > exitedRetention))
	})
}

// end closes a session for a reason its recording keeps.
func (m *Module) end(id, reason string) bool {
	s := m.find(id)
	if s == nil {
		return false
	}
	s.mu.Lock()
	if s.reason == "" {
		s.reason = reason
	}
	s.mu.Unlock()
	n := 0
	m.closeWhere(func(i Info) bool {
		if i.ID == id {
			n++
			return true
		}
		return false
	})
	return n > 0
}

// Terminate ends a running session, for Remote Access's End Session.
func (m *Module) Terminate(id, reason string) bool {
	s := m.find(id)
	if s == nil {
		return false
	}
	s.mu.Lock()
	running := s.info.State == "running"
	s.mu.Unlock()
	return running && m.end(id, reason)
}

// Running reports whether a session is open.
func (m *Module) Running(id string) bool {
	s := m.find(id)
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.info.State == "running" || s.info.State == "starting"
}

// announce prints text into a session for everyone attached and marks it
// recorded or not.
func (m *Module) announce(id, text string, recorded bool) {
	s := m.find(id)
	if s == nil {
		return
	}
	chunk := []byte(text)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.info.Recorded = recorded
	if s.info.Graphical != "" {
		// A desktop has no text to print into: the page shows the
		// recording state from Recorded.
		return
	}
	s.scroll = append(s.scroll, chunk...)
	for ch := range s.subs {
		select {
		case ch <- chunk:
		default:
			m.unsubscribeLocked(s, ch)
		}
	}
}

// setCommands replaces a live session's command policy.
func (m *Module) setCommands(id string, rules []CommandRule) {
	if s := m.find(id); s != nil {
		s.mu.Lock()
		s.commands = rules
		s.mu.Unlock()
	}
}

// Backend is a running service session's backend (an SFTP file browser or
// a port forward), for its owner only; touch marks the session active.
// Anything else, or someone else's, is not found.
func (m *Module) Backend(id, ownerID string) (backend terminal.Session, touch func(), ok bool) {
	s := m.find(id)
	if s == nil {
		return nil, nil, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.info.Service == "" || s.info.OwnerID != ownerID || s.info.State != "running" || s.backend == nil {
		return nil, nil, false
	}
	return s.backend, func() {
		s.mu.Lock()
		s.info.LastActivity = time.Now()
		rec := s.rec
		s.mu.Unlock()
		if rec != nil {
			// Counts as input for the idle limit; nothing is recorded.
			rec.Input(nil)
		}
	}, true
}

// Shutdown closes every session when Core stops.
func (m *Module) Shutdown() { m.closeWhere(func(Info) bool { return true }) }

func token() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Owned counts the live terminal sessions a user started and, when close
// is set, ends them: offboarding and suspension must not leave a shell
// running for someone who can no longer sign in.
func (m *Module) Owned(username string, close bool) int {
	n := 0
	m.mu.Lock()
	for _, s := range m.sessions {
		s.mu.Lock()
		if s.info.Owner == username {
			n++
		}
		s.mu.Unlock()
	}
	m.mu.Unlock()
	if close && n > 0 {
		m.closeWhere(func(i Info) bool { return i.Owner == username })
	}
	return n
}
