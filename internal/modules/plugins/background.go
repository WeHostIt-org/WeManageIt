package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

// What API 3 plugins run outside a page: job handlers as Executions,
// schedules, a start-up handler, and public hooks.

const scheduleSchema = `CREATE TABLE IF NOT EXISTS plugin_schedule_runs(plugin text NOT NULL REFERENCES plugins(id) ON DELETE CASCADE,connection text NOT NULL,
 handler text NOT NULL,last_at timestamptz NOT NULL DEFAULT '-infinity',ok boolean,error text NOT NULL DEFAULT '',PRIMARY KEY(plugin,connection,handler));`

func (m *Module) registerExtensions(mux *http.ServeMux) {
	m.registerConnections(mux)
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
}

// QueueJob queues a job handler as a plugin.job Execution for u.
func (m *Module) QueueJob(ctx context.Context, u platform.User, p *Installed, handler string, args map[string]any, connection string) (string, error) {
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
		jobPayload{Plugin: p.ID, Handler: handler, Args: args, Connection: connection, Caller: &Caller{ID: u.ID, Username: u.Username, Role: u.Role}})
	return j.ID, err
}

func (m *Module) queueJob(w http.ResponseWriter, r *http.Request, p Installed, handler string, in CallInput) {
	id, err := m.QueueJob(r.Context(), platform.CurrentUser(r), &p, handler, in.Args, in.Connection)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	platform.Audit(m.DB, r, "plugin.call", p.ID+"/"+handler, "queued "+id)
	platform.JSON(w, 202, map[string]any{"job": id, "result": map[string]any{"message": "Queued as an Execution", "job": id}})
}

// runJob runs a queued job handler, its ctx.log going to the Execution.
func (m *Module) runJob(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var in jobPayload
	if err := json.Unmarshal(raw, &in); err != nil {
		return err
	}
	ctx = withInvocation(ctx, invocation{Connection: in.Connection, Caller: in.Caller, Log: out})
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
	rows, err := m.DB.Query(r.Context(), `SELECT connection,handler,NULLIF(last_at,'-infinity'),ok,error FROM plugin_schedule_runs WHERE plugin=$1 ORDER BY 1,2`, r.PathValue("id"))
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
		if p.Manifest.API < 3 || (p.Manifest.Startup == "" && len(p.Manifest.Schedules) == 0 && len(polls) == 0) {
			continue
		}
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
		res, err := m.Run(withInvocation(ctx, invocation{Connection: conn, Log: &logs}), p.ID, handler, nil)
		msg := ""
		switch {
		case err != nil:
			msg = err.Error()
		case res.Error != "":
			msg = res.Error
		}
		if msg != "" && ctx.Err() == nil {
			log.Printf("Plugin %s: %s failed: %s", p.ID, handler, msg)
		}
		if s != nil {
			_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE plugin_schedule_runs SET ok=$4,error=$5 WHERE plugin=$1 AND connection=$2 AND handler=$3`, p.ID, conn, handler, msg == "", msg)
		}
	}()
}

// hookSlots bounds how many hook calls run at once: hooks are public, so
// each would otherwise start a handler.
var hookSlots = make(chan struct{}, 4)

// RegisterPublic adds the routes services call: plugin hooks, each
// authenticated by its plugin.
func (m *Module) RegisterPublic(public *http.ServeMux) {
	public.HandleFunc("POST /hooks/plugins/{plugin}/{hook}/{conn}", m.hook)
	// Webhook event sources (API 4): Core checks the secret first.
	public.HandleFunc("POST /hooks/plugin-events/{plugin}/{source}/{conn}", m.webhook)
}

func (m *Module) hook(w http.ResponseWriter, r *http.Request) {
	p, _, err := m.Plugin(r.Context(), r.PathValue("plugin"))
	if err != nil || p.Manifest.API < 3 {
		platform.Error(w, 404, "Not found")
		return
	}
	handler := ""
	for _, h := range p.Manifest.Hooks {
		if h.ID == r.PathValue("hook") {
			handler = h.Handler
		}
	}
	conn := r.PathValue("conn")
	if conn == "default" {
		conn = ""
	}
	if handler == "" || (conn == "") == p.Manifest.Connection.Multiple {
		platform.Error(w, 404, "Not found")
		return
	}
	select {
	case hookSlots <- struct{}{}:
		defer func() { <-hookSlots }()
	default:
		w.Header().Set("Retry-After", "5")
		platform.Error(w, 503, "Busy; try again")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		platform.Error(w, 413, "Hook bodies are up to 1 MiB")
		return
	}
	headers := map[string]string{}
	for k, v := range r.Header {
		if k != "Cookie" {
			headers[strings.ToLower(k)] = strings.Join(v, ", ")
		}
	}
	ctx := withInvocation(r.Context(), invocation{Connection: conn})
	res, err := m.Run(ctx, p.ID, handler, map[string]any{"body": string(body), "headers": headers, "address": platform.ClientAddress(r)})
	if err != nil {
		platform.Error(w, 404, "Not found")
		return
	}
	if res.Error != "" {
		platform.Error(w, 400, res.Error)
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
