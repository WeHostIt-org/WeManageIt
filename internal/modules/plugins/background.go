package plugins

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

// What API 3 plugins run outside a page: job handlers as Executions,
// schedules, a start-up handler, and public hooks.

// plugin_hook_keys holds each connection's hook key (sealed), part of its
// hook addresses; plugin_environments the servers an administrator chose
// for a connection's containers (host.go).
const scheduleSchema = `CREATE TABLE IF NOT EXISTS plugin_schedule_runs(plugin text NOT NULL REFERENCES plugins(id) ON DELETE CASCADE,connection text NOT NULL,
 handler text NOT NULL,last_at timestamptz NOT NULL DEFAULT '-infinity',ok boolean,error text NOT NULL DEFAULT '',PRIMARY KEY(plugin,connection,handler));
CREATE TABLE IF NOT EXISTS plugin_hook_keys(plugin text NOT NULL REFERENCES plugins(id) ON DELETE CASCADE,connection text NOT NULL,key text NOT NULL,PRIMARY KEY(plugin,connection));
CREATE TABLE IF NOT EXISTS plugin_environments(plugin text NOT NULL REFERENCES plugins(id) ON DELETE CASCADE,connection text NOT NULL,environment text NOT NULL,PRIMARY KEY(plugin,connection,environment));`

func (m *Module) registerExtensions(mux *http.ServeMux) {
	m.registerConnections(mux)
	m.registerWorkspaces(mux)
	m.registerTenants(mux)
	m.registerAreas(mux)
	m.registerCoreCalls(mux)
	m.registerContributions(mux)
	m.registerEvents(mux)
	mux.HandleFunc("GET /api/plugins/{id}/schedules", m.scheduleRuns)
	if m.Jobs != nil {
		m.Jobs.Handle("plugin.job", m.runJob)
	}
}

// jobPayload is a queued job handler call.
type jobPayload struct {
	Plugin     string         `json:"plugin"`
	Handler    string         `json:"handler"`
	Args       map[string]any `json:"args"`
	Connection string         `json:"connection,omitempty"`
	Caller     *Caller        `json:"caller,omitempty"`
	// API 6: the scope the call named and the caller's own role in the
	// connection's workspace when queued.
	Scope         *Scope `json:"scope,omitempty"`
	WorkspaceRole string `json:"workspaceRole,omitempty"`
}

// QueueJob queues a job handler as a plugin.job Execution for u.
func (m *Module) QueueJob(ctx context.Context, u platform.User, p *Installed, handler string, args map[string]any, connection string) (string, error) {
	return m.queueFor(ctx, u, p, handler, args, invocation{Connection: connection})
}

// queueFor queues a job handler for the call inv describes.
func (m *Module) queueFor(ctx context.Context, u platform.User, p *Installed, handler string, args map[string]any, inv invocation) (string, error) {
	connection := inv.Connection
	if m.Jobs == nil {
		return "", errors.New("Executions are unavailable")
	}
	h, ok := p.Manifest.Handlers[handler]
	if !ok || h.Mode != "job" {
		return "", fmt.Errorf("%s has no job handler %q", p.Manifest.Name, handler)
	}
	if args == nil {
		args = map[string]any{}
	}
	label := h.Label
	if label == "" {
		label = handler
	}
	j, err := m.Jobs.Enqueue(ctx, u, "plugin.job", "plugin:"+p.ID, p.Manifest.Name+": "+label,
		jobPayload{Plugin: p.ID, Handler: handler, Args: args, Connection: connection, Caller: &Caller{ID: u.ID, Username: u.Username, Role: u.Role}, Scope: inv.Scope, WorkspaceRole: inv.WorkspaceRole})
	return j.ID, err
}

func (m *Module) queueJob(w http.ResponseWriter, r *http.Request, p Installed, handler string, in CallInput, inv invocation) {
	u := platform.CurrentUser(r)
	if c := inv.Caller; c != nil {
		// The Execution runs as the caller with their own role.
		u.Role = c.Role
	}
	id, err := m.queueFor(r.Context(), u, &p, handler, in.Args, inv)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	platform.Audit(m.DB, r, "plugin.call", auditResource(p.ID, handler, p.Manifest.Handlers[handler], in.Args), "queued "+id)
	platform.JSON(w, 202, map[string]any{"job": id, "result": map[string]any{"message": "Queued as an Execution", "job": id}})
}

// runJob runs a queued job handler, its ctx.log going to the Execution.
func (m *Module) runJob(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var in jobPayload
	if err := json.Unmarshal(raw, &in); err != nil {
		return err
	}
	inv := invocation{Connection: in.Connection, Caller: in.Caller, Log: out, Scope: in.Scope, WorkspaceRole: in.WorkspaceRole, Background: "job"}
	if err := m.guardJob(ctx, in, &inv); err != nil {
		return err
	}
	ctx = withInvocation(ctx, inv)
	res, err := m.Run(ctx, in.Plugin, in.Handler, in.Args)
	if err != nil {
		return err
	}
	if res.Error != "" {
		if res.Logs != "" {
			fmt.Fprintln(out, res.Logs)
		}
		return errors.New(res.Error)
	}
	var outcome struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(res.Result, &outcome) == nil && outcome.Message != "" {
		fmt.Fprintln(out, outcome.Message)
	}
	return nil
}

// guardJob checks a queued guarded job (API 11) again when it starts: the
// person who queued it must still be active and hold its right, its switch
// must still be on and the Change Calendar must allow it now, since any of
// them may have changed while it waited in the queue.
func (m *Module) guardJob(ctx context.Context, in jobPayload, inv *invocation) error {
	p, own, err := m.Plugin(ctx, in.Plugin)
	if err != nil {
		return err
	}
	h, ok := p.Manifest.Handlers[in.Handler]
	if !ok || p.Manifest.API < 11 || !h.NeedsPerson() {
		return nil
	}
	if in.Caller == nil || in.Caller.ID == "" {
		return errors.New("This action runs only for the person who asked for it, and the job names nobody")
	}
	var u platform.User
	if err := m.DB.QueryRow(ctx, `SELECT id::text,username,role FROM users WHERE id::text=$1 AND status='active'`, in.Caller.ID).Scan(&u.ID, &u.Username, &u.Role); err != nil {
		return errors.New("The account that asked for this action is no longer active")
	}
	if err := m.guard(platform.WithUser(ctx, u), &p, in.Handler, h, in.Connection, own, in.Args, u); err != nil {
		return err
	}
	inv.Guarded = true
	return nil
}

// ScheduleRun is a schedule's last run for one connection.
type ScheduleRun struct {
	Connection string     `json:"connection"`
	Handler    string     `json:"handler"`
	LastAt     *time.Time `json:"lastAt"`
	OK         *bool      `json:"ok"`
	Error      string     `json:"error"`
}

func (m *Module) scheduleRuns(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT connection,handler,NULLIF(last_at,'-infinity'),ok,error FROM plugin_schedule_runs WHERE plugin=$1 AND connection NOT IN(SELECT id::text FROM plugin_tenant_connections WHERE plugin=$1) ORDER BY 1,2`, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load schedule runs")
		return
	}
	defer rows.Close()
	out := []ScheduleRun{}
	for rows.Next() {
		var s ScheduleRun
		if rows.Scan(&s.Connection, &s.Handler, &s.LastAt, &s.OK, &s.Error) == nil {
			out = append(out, s)
		}
	}
	platform.JSON(w, 200, out)
}

// RunBackground runs schedules and start-up handlers until ctx ends.
// Start-up handlers run once per plugin version and connection after Core
// starts; schedules are claimed in the database, so several Core replicas
// run each one once per interval.
func (m *Module) RunBackground(ctx context.Context) {
	started := map[string]bool{}
	var running sync.Map
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	var pruned time.Time
	for {
		m.expireInstalls(ctx)
		m.backgroundTick(ctx, started, &running)
		if time.Since(pruned) > time.Hour {
			pruned = time.Now()
			m.pruneEvents(ctx)
			m.pruneBundles()
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (m *Module) backgroundTick(ctx context.Context, started map[string]bool, running *sync.Map) {
	list, err := m.Plugins(ctx)
	if err != nil {
		return
	}
	for i := range list {
		p := &list[i]
		polls := []pluginkit.Source{}
		if p.Manifest.API >= 4 {
			for _, s := range p.Manifest.Sources {
				if s.Poll != "" {
					polls = append(polls, s)
				}
			}
		}
		if _, ok := assetContribution(&p.Manifest); ok && m.Host.Assets != nil {
			// The inventory collects contributed assets itself (core6.go).
			if conns, err := m.ConnectionIDs(ctx, p); err == nil {
				for _, conn := range conns {
					m.registerAssets(p, conn)
				}
			}
		}
		if p.Manifest.API < 3 || (p.Manifest.Startup == "" && len(p.Manifest.Schedules) == 0 && len(polls) == 0) {
			continue
		}
		m.tenantBackground(ctx, running, p)
		conns, err := m.ConnectionIDs(ctx, p)
		if err != nil {
			continue
		}
		for _, conn := range conns {
			if p.Manifest.Startup != "" {
				key := p.ID + "@" + p.Version + "/" + conn
				if !started[key] {
					started[key] = true
					m.background(ctx, running, p, conn, p.Manifest.Startup, nil)
				}
			}
			for _, s := range p.Manifest.Schedules {
				m.background(ctx, running, p, conn, s.Handler, &s)
			}
			for _, s := range polls {
				m.poll(ctx, running, p, conn, s)
			}
		}
	}
}

// background runs one handler for a connection unless it is running
// already; a schedule first claims its interval.
func (m *Module) background(ctx context.Context, running *sync.Map, p *Installed, conn, handler string, s *pluginkit.Schedule) {
	m.backgroundRun(ctx, running, p, invocation{Connection: conn, Background: "schedule"}, handler, s)
}

func (m *Module) backgroundRun(ctx context.Context, running *sync.Map, p *Installed, inv invocation, handler string, s *pluginkit.Schedule) {
	conn := inv.Connection
	key := p.ID + "/" + conn + "/" + handler
	if _, busy := running.LoadOrStore(key, true); busy {
		return
	}
	if s != nil {
		_, _ = m.DB.Exec(ctx, `INSERT INTO plugin_schedule_runs(plugin,connection,handler) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, p.ID, conn, handler)
		tag, err := m.DB.Exec(ctx, `UPDATE plugin_schedule_runs SET last_at=now() WHERE plugin=$1 AND connection=$2 AND handler=$3 AND last_at <= now()-make_interval(secs => $4)`,
			p.ID, conn, handler, s.Interval().Seconds())
		if err != nil || tag.RowsAffected() == 0 {
			running.Delete(key)
			return
		}
	}
	go func() {
		defer running.Delete(key)
		var logs strings.Builder
		inv.Log = &logs
		res, err := m.Run(withInvocation(ctx, inv), p.ID, handler, nil)
		msg := ""
		switch {
		case err != nil:
			msg = err.Error()
		case res.Error != "":
			msg = res.Error
		}
		if msg != "" && ctx.Err() == nil {
			slog.ErrorContext(ctx, "Plugin: scheduled handler failed", "plugin", p.ID, "handler", handler, "error", msg)
		}
		if s != nil {
			_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE plugin_schedule_runs SET ok=$4,error=$5 WHERE plugin=$1 AND connection=$2 AND handler=$3`, p.ID, conn, handler, msg == "", msg)
		}
	}()
}

// hookSlots bounds how many signed webhook calls (events.go) run at once,
// and hookRuns how many plugin hook calls do: they are separate pools, so
// a flood at one cannot starve the other. Both are taken only after the
// request is read and authenticated.
var (
	hookSlots = make(chan struct{}, 4)
	hookRuns  = make(chan struct{}, 4)
)

// hookLimit limits each address's hook requests, failed ones included.
var hookLimit = newRateLimit(60, time.Minute, 10000)

// RegisterPublic adds the routes services call: plugin hooks, each
// authenticated by its connection's hook key and then by its plugin.
func (m *Module) RegisterPublic(public *http.ServeMux) {
	public.HandleFunc("POST /hooks/plugins/{plugin}/{hook}/{conn}/{key}", m.hook)
	// Addresses from before hook keys are refused like unknown ones.
	public.HandleFunc("POST /hooks/plugins/{plugin}/{hook}/{conn}", func(w http.ResponseWriter, _ *http.Request) { platform.Error(w, 404, "Not found") })
	// Webhook event sources (API 4): Core checks the secret first.
	public.HandleFunc("POST /hooks/plugin-events/{plugin}/{source}/{conn}", m.webhook)
	// WebSockets to pinned hosts (API 6, sockets.go): the token is the
	// sub-protocol, as a WebSocket carries no Authorization header.
	public.HandleFunc("GET "+socketPath, m.socket)
}

// hookKey is a connection's hook key, made on first use.
func (m *Module) hookKey(ctx context.Context, plugin, conn string) (string, error) {
	var sealed string
	if err := m.DB.QueryRow(ctx, `SELECT key FROM plugin_hook_keys WHERE plugin=$1 AND connection=$2`, plugin, conn).Scan(&sealed); err == nil {
		return m.Vault.Open(sealed)
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	key := hex.EncodeToString(raw)
	if _, err := m.DB.Exec(ctx, `INSERT INTO plugin_hook_keys(plugin,connection,key) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, plugin, conn, m.Vault.Seal(key)); err != nil {
		return "", err
	}
	// Another run may have made it first.
	if err := m.DB.QueryRow(ctx, `SELECT key FROM plugin_hook_keys WHERE plugin=$1 AND connection=$2`, plugin, conn).Scan(&sealed); err != nil {
		return "", err
	}
	return m.Vault.Open(sealed)
}

// hookAllowed checks a hook request's key against its connection's, in
// constant time. A connection that does not exist, is not set up, or has
// no key yet has no hook.
func (m *Module) hookAllowed(ctx context.Context, p *Installed, conn, key string) bool {
	if p.Manifest.Connection.Multiple {
		if _, configured, err := m.connectionValues(ctx, p, conn); err != nil || !configured {
			return false
		}
	} else if !p.Configured {
		return false
	}
	var sealed string
	if m.DB.QueryRow(ctx, `SELECT key FROM plugin_hook_keys WHERE plugin=$1 AND connection=$2`, p.ID, conn).Scan(&sealed) != nil {
		return false
	}
	want, err := m.Vault.Open(sealed)
	return err == nil && len(key) == len(want) && subtle.ConstantTimeCompare([]byte(key), []byte(want)) == 1
}

func (m *Module) hook(w http.ResponseWriter, r *http.Request) {
	notFound := func() { platform.Error(w, 404, "Not found") }
	if !hookLimit.allow(platform.ClientAddress(r)) {
		w.Header().Set("Retry-After", "60")
		platform.Error(w, 429, "Too many requests; try again later")
		return
	}
	p, _, err := m.Plugin(r.Context(), r.PathValue("plugin"))
	if err != nil || p.Manifest.API < 3 {
		notFound()
		return
	}
	var hook *pluginkit.Hook
	for i := range p.Manifest.Hooks {
		if p.Manifest.Hooks[i].ID == r.PathValue("hook") {
			hook = &p.Manifest.Hooks[i]
		}
	}
	conn := r.PathValue("conn")
	if conn == "default" {
		conn = ""
	}
	if hook == nil || (conn == "") == p.Manifest.Connection.Multiple {
		notFound()
		return
	}
	// The body is read and the key checked before a slot is taken, so
	// unauthenticated requests cannot hold the slots.
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		platform.Error(w, 413, "Hook bodies are up to 1 MiB")
		return
	}
	if !m.hookAllowed(r.Context(), &p, conn, r.PathValue("key")) {
		notFound()
		return
	}
	select {
	case hookRuns <- struct{}{}:
		defer func() { <-hookRuns }()
	default:
		w.Header().Set("Retry-After", "5")
		platform.Error(w, 503, "Busy; try again")
		return
	}
	headers := map[string]string{}
	for k, v := range r.Header {
		lower := strings.ToLower(k)
		// The service's own token reaches the handler only when the hook
		// asks for it.
		if lower == "cookie" || (lower == "authorization" && !hook.Authorization) {
			continue
		}
		headers[lower] = strings.Join(v, ", ")
	}
	ctx := withInvocation(r.Context(), invocation{Connection: conn, Hook: hook})
	res, err := m.Run(ctx, p.ID, hook.Handler, map[string]any{"body": string(body), "headers": headers, "address": platform.ClientAddress(r)})
	if err != nil {
		slog.ErrorContext(ctx, "Plugin: hook could not run", "plugin", p.ID, "hook", hook.ID, "request_id", platform.RequestID(r.Context()), "error", err)
		platform.Error(w, 503, "The hook cannot take this request now")
		return
	}
	if res.Error != "" {
		// The handler's error stays in Core's log: it may describe more
		// than the caller should learn.
		slog.ErrorContext(ctx, "Plugin: hook failed", "plugin", p.ID, "hook", hook.ID, "request_id", platform.RequestID(r.Context()), "error", res.Error)
		platform.Error(w, 400, "The hook could not process this request")
		return
	}
	// A handler can choose the answer's status.
	var answer struct {
		Status int `json:"status"`
		Body   any `json:"body"`
	}
	if json.Unmarshal(res.Result, &answer) == nil && answer.Status >= 200 && answer.Status < 600 {
		platform.JSON(w, answer.Status, answer.Body)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(res.Result)
}

// rateLimit allows each key up to n events per window. It tracks at most
// size keys: when full it forgets finished windows, and then the oldest
// half, so a flood of addresses never refuses everyone.
type rateLimit struct {
	mu     sync.Mutex
	n      int
	window time.Duration
	size   int
	seen   map[string]*rateWindow
}

type rateWindow struct {
	start time.Time
	count int
}

func newRateLimit(n int, window time.Duration, size int) *rateLimit {
	return &rateLimit{n: n, window: window, size: size, seen: map[string]*rateWindow{}}
}

func (l *rateLimit) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	w, ok := l.seen[key]
	if !ok || now.Sub(w.start) >= l.window {
		if !ok && len(l.seen) >= l.size {
			l.prune(now)
		}
		w = &rateWindow{start: now}
		l.seen[key] = w
	}
	w.count++
	return w.count <= l.n
}

func (l *rateLimit) prune(now time.Time) {
	for k, w := range l.seen {
		if now.Sub(w.start) >= l.window {
			delete(l.seen, k)
		}
	}
	if len(l.seen) < l.size {
		return
	}
	starts := make([]time.Time, 0, len(l.seen))
	for _, w := range l.seen {
		starts = append(starts, w.start)
	}
	slices.SortFunc(starts, func(a, b time.Time) int { return a.Compare(b) })
	cut := starts[len(starts)/2]
	for k, w := range l.seen {
		if !w.start.After(cut) {
			delete(l.seen, k)
		}
	}
}
