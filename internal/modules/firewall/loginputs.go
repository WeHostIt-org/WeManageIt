package firewall

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/applog"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
	"wemanageit/internal/telemetry/logql"
	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/promql"
)

// Log Inputs turn the log lines of firewall appliances into security
// events. The lines come through Observe, which stores them like any other
// log: from the collector's syslog port, an agent's log file, or a push
// token. An input picks lines by their labels and says how to read them
// (internal/applog). Lines are read as they arrive, on the Core that
// received them, so an appliance's wrong clock loses nothing.

const schemaLogInputs = `
ALTER TABLE sec_events DROP CONSTRAINT IF EXISTS sec_events_source_check;
ALTER TABLE sec_events ADD CONSTRAINT sec_events_source_check CHECK(source IN ('fail2ban','crowdsec','pangolin','cloudflare','traefik','host_fw','ids','netflow','proxmox','appliance'));
CREATE TABLE fw_log_inputs(
 id uuid PRIMARY KEY, name text NOT NULL, template text NOT NULL, labels jsonb NOT NULL, mapping jsonb NOT NULL,
 environment_id uuid REFERENCES environments(id) ON DELETE CASCADE, enabled boolean NOT NULL DEFAULT true, allowed boolean NOT NULL DEFAULT false,
 revision integer NOT NULL DEFAULT 1, created_by text NOT NULL DEFAULT '', created_at timestamptz NOT NULL DEFAULT now(),
 lines bigint NOT NULL DEFAULT 0, events bigint NOT NULL DEFAULT 0, unread bigint NOT NULL DEFAULT 0, lost bigint NOT NULL DEFAULT 0,
 last_line_at timestamptz, last_event_at timestamptz);
INSERT INTO module_migrations VALUES('firewall',17);`

// applianceSource is the event source of Log Inputs.
const applianceSource = "appliance"

const (
	maxLogInputs = 50
	// logQueue is how many matching lines wait to be read; beyond it they
	// are counted as lost here (Observe still stores them).
	logQueue = 20000
	logBatch = 2000
	// logInputsFor is how long the list of inputs is kept between reads.
	logInputsFor = 10 * time.Second
	previewLines = 50
)

// LogInput is an input as listed.
type LogInput struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	Template string            `json:"template"`
	Labels   map[string]string `json:"labels"`
	Mapping  applog.Mapping    `json:"mapping"`
	// EnvironmentID ties the events to a Server; without it they carry the
	// line's own, or none and are shown to administrators only.
	EnvironmentID string `json:"environmentId"`
	Server        string `json:"server"`
	Enabled       bool   `json:"enabled"`
	// Allowed also keeps traffic that was let through.
	Allowed  bool `json:"allowed"`
	Revision int  `json:"revision"`
	// Lines matched the labels; Events were kept from them, Unread were
	// not about traffic or could not be read, Lost came too fast.
	Lines       int64      `json:"lines"`
	Events      int64      `json:"events"`
	Unread      int64      `json:"unread"`
	Lost        int64      `json:"lost"`
	LastLineAt  *time.Time `json:"lastLineAt,omitempty"`
	LastEventAt *time.Time `json:"lastEventAt,omitempty"`
}

// LogInputWrite adds or changes an input.
type LogInputWrite struct {
	Name          string            `json:"name"`
	Template      string            `json:"template"`
	Labels        map[string]string `json:"labels"`
	Mapping       *applog.Mapping   `json:"mapping,omitempty"`
	EnvironmentID string            `json:"environmentId"`
	Enabled       bool              `json:"enabled"`
	Allowed       bool              `json:"allowed"`
	Revision      int               `json:"revision"`
}

// LogInputsView lists the inputs with the templates to choose from.
type LogInputsView struct {
	Inputs    []LogInput        `json:"inputs"`
	Templates []applog.Template `json:"templates"`
	// SourceOn is false when the source is turned off in the settings.
	SourceOn bool `json:"sourceOn"`
	// Observe is false when there is no log store to read from.
	Observe bool `json:"observe"`
}

func (in *LogInputWrite) check() error {
	in.Name = printable(strings.TrimSpace(in.Name), 80)
	if in.Name == "" {
		return errors.New("Name the input")
	}
	t, ok := applog.TemplateByID(in.Template)
	if !ok {
		return errors.New("Choose how the lines are written")
	}
	if in.Mapping == nil {
		in.Mapping = &t.Mapping
	}
	if err := in.Mapping.Check(); err != nil {
		return err
	}
	if in.EnvironmentID != "" && !uuidLike(in.EnvironmentID) {
		return errors.New("Choose a Server")
	}
	return checkSelector(in.Labels)
}

// checkSelector asks for at least one label, so an input never reads every
// log line there is.
func checkSelector(labels map[string]string) error {
	if len(labels) == 0 || len(labels) > 10 {
		return errors.New("Say which lines to read with 1 to 10 labels")
	}
	for k, v := range labels {
		if k == "" || len(k) > 100 || v == "" || len(v) > 300 || strings.ContainsAny(k+v, "\r\n\x00") {
			return errors.New("A label has a name and a value")
		}
	}
	return nil
}

func (m *Module) logInputs(ctx context.Context) ([]LogInput, error) {
	rows, err := m.DB.Query(ctx, `SELECT i.id::text,i.name,i.template,i.labels,i.mapping,COALESCE(i.environment_id::text,''),COALESCE(e.name,''),i.enabled,i.allowed,i.revision,i.lines,i.events,i.unread,i.lost,i.last_line_at,i.last_event_at
 FROM fw_log_inputs i LEFT JOIN environments e ON e.id=i.environment_id ORDER BY lower(i.name),i.created_at`)
	if err != nil {
		return nil, err
	}
	return pgx.AppendRows([]LogInput{}, rows, pgx.RowToStructByPos[LogInput])
}

func (m *Module) listLogInputs(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	list, err := m.logInputs(r.Context())
	s, serr := m.Settings(r.Context())
	if err != nil || serr != nil {
		platform.Error(w, 500, "Could not read the log inputs")
		return
	}
	platform.JSON(w, 200, LogInputsView{Inputs: list, Templates: applog.Templates, SourceOn: s.SourceOn(applianceSource), Observe: m.RecentLogs != nil})
}

func (m *Module) addLogInput(w http.ResponseWriter, r *http.Request) { m.writeLogInput(w, r, "") }
func (m *Module) saveLogInput(w http.ResponseWriter, r *http.Request) {
	m.writeLogInput(w, r, r.PathValue("id"))
}

func (m *Module) writeLogInput(w http.ResponseWriter, r *http.Request, id string) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in LogInputWrite
	if decodeLimited(w, r, &in, 32<<10) != nil {
		platform.Error(w, 400, "Invalid log input")
		return
	}
	if err := in.check(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	failed := func() { platform.Error(w, 500, "Could not save the log input") }
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		failed()
		return
	}
	defer tx.Rollback(ctx)
	var env any
	if in.EnvironmentID != "" {
		var found bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM environments WHERE id::text=$1)`, in.EnvironmentID).Scan(&found); err != nil || !found {
			platform.Error(w, 404, "Server not found")
			return
		}
		env = in.EnvironmentID
	}
	labels, _ := json.Marshal(in.Labels)
	mapping, _ := json.Marshal(in.Mapping)
	action, status := "firewall.log-input.add", 201
	if id == "" {
		id = platform.ID()
		tag, err := tx.Exec(ctx, `INSERT INTO fw_log_inputs(id,name,template,labels,mapping,environment_id,enabled,allowed,created_by)
 SELECT $1::uuid,$2,$3,$4,$5,$6::uuid,$7,$8,$9 WHERE (SELECT count(*) FROM fw_log_inputs)<$10`, id, in.Name, in.Template, labels, mapping, env, in.Enabled, in.Allowed, u.Username, maxLogInputs)
		if err != nil {
			failed()
			return
		}
		if tag.RowsAffected() == 0 {
			platform.Error(w, 409, "There are 50 log inputs already; remove one first")
			return
		}
	} else {
		action, status = "firewall.log-input.change", 200
		var rev int
		if err := tx.QueryRow(ctx, `SELECT revision FROM fw_log_inputs WHERE id::text=$1 FOR UPDATE`, id).Scan(&rev); err != nil {
			platform.Error(w, 404, "There is no such log input")
			return
		}
		if rev != in.Revision {
			platform.Error(w, 409, "The log input changed since you opened it; reload and try again")
			return
		}
		if _, err := tx.Exec(ctx, `UPDATE fw_log_inputs SET name=$2,template=$3,labels=$4,mapping=$5,environment_id=$6::uuid,enabled=$7,allowed=$8,revision=revision+1 WHERE id::text=$1`,
			id, in.Name, in.Template, labels, mapping, env, in.Enabled, in.Allowed); err != nil {
			failed()
			return
		}
	}
	if err := platform.AuditTx(ctx, tx, r, action, id, "success", nil, map[string]any{"name": in.Name, "template": in.Template, "labels": in.Labels, "enabled": in.Enabled}); err != nil || tx.Commit(ctx) != nil {
		failed()
		return
	}
	m.logTap.at.Store(0)
	_ = live.Publish(ctx, m.DB, "/firewall/log-inputs")
	list, err := m.logInputs(ctx)
	if i := slices.IndexFunc(list, func(x LogInput) bool { return x.ID == id }); err == nil && i >= 0 {
		platform.JSON(w, status, list[i])
		return
	}
	failed()
}

func (m *Module) removeLogInput(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	var name string
	if err := m.DB.QueryRow(ctx, `DELETE FROM fw_log_inputs WHERE id::text=$1 RETURNING name`, id).Scan(&name); err != nil {
		platform.Error(w, 404, "There is no such log input")
		return
	}
	m.logTap.at.Store(0)
	_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "firewall.log-input.remove", id, "success", map[string]any{"name": name}))
	_ = live.Publish(ctx, m.DB, "/firewall/log-inputs")
	w.WriteHeader(http.StatusNoContent)
}

// LogPreviewInput asks how lines would be read: the lines given, or the
// newest ones with the labels.
type LogPreviewInput struct {
	Template string            `json:"template"`
	Mapping  *applog.Mapping   `json:"mapping,omitempty"`
	Labels   map[string]string `json:"labels,omitempty"`
	Lines    []string          `json:"lines,omitempty"`
}

// LogPreviewLine is how one line reads.
type LogPreviewLine struct {
	Line string `json:"line"`
	// Read is false for a line that would be left out; Why says so.
	Read   bool              `json:"read"`
	Why    string            `json:"why"`
	Record applog.Record     `json:"record"`
	Fields map[string]string `json:"fields"`
}

func (m *Module) previewLogs(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in LogPreviewInput
	if decodeLimited(w, r, &in, 512<<10) != nil {
		platform.Error(w, 400, "Invalid preview")
		return
	}
	t, ok := applog.TemplateByID(in.Template)
	if !ok {
		platform.Error(w, 400, "Choose how the lines are written")
		return
	}
	mapping := t.Mapping
	if in.Mapping != nil {
		if err := in.Mapping.Check(); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		mapping = *in.Mapping
	}
	lines := in.Lines
	if len(lines) == 0 {
		if err := checkSelector(in.Labels); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		if m.RecentLogs == nil {
			platform.Error(w, 409, "Observe is not installed, so there are no lines to read; paste some instead")
			return
		}
		var err error
		if lines, err = m.RecentLogs(r.Context(), in.Labels, previewLines); err != nil {
			platform.Error(w, 502, "Reading the newest lines failed")
			return
		}
	}
	out := []LogPreviewLine{}
	for _, l := range lines[:min(len(lines), previewLines)] {
		p := LogPreviewLine{Line: clip(l, 4000), Fields: applog.Fields(t.Layout, l)}
		p.Record, p.Read = applog.Read(t.Layout, mapping, l)
		switch {
		case p.Read:
		case len(p.Fields) == 0:
			p.Why = "The line is not written this way"
		case p.Record.Source == "":
			p.Why = "None of the source fields holds an address"
		case p.Record.Raw == "":
			p.Why = "None of the action fields has a value"
		default:
			p.Why = "It is not known whether \"" + printable(p.Record.Raw, 60) + "\" blocks or allows"
		}
		if p.Fields == nil {
			p.Fields = map[string]string{}
		}
		out = append(out, p)
	}
	platform.JSON(w, 200, out)
}

// logTap holds what every Core needs to read lines as they arrive.
type logTap struct {
	inputs atomic.Pointer[[]compiledInput]
	at     atomic.Int64 // when inputs were read, in Unix nanoseconds
	queue  chan pendingLine
	lost   atomic.Int64
}

type compiledInput struct {
	id, name, layout, env string
	labels                map[string]string
	mapping               applog.Mapping
	allowed               bool
}

type pendingLine struct {
	input *compiledInput
	at    time.Time
	env   string
	key   string
	body  string
}

func (c *compiledInput) matches(l model.Labels) bool {
	for k, v := range c.labels {
		if l.Get(k) != v {
			return false
		}
	}
	return true
}

// WatchLogs takes the lines Observe has just stored, and queues those an
// input reads. It never blocks.
func (m *Module) WatchLogs(lines []model.LogLine) {
	list := m.logTap.inputs.Load()
	if list == nil || len(*list) == 0 {
		return
	}
	for i := range lines {
		l := &lines[i]
		for j := range *list {
			in := &(*list)[j]
			if !in.matches(l.Labels) {
				continue
			}
			p := pendingLine{input: in, at: time.Unix(0, l.T).UTC(), env: in.env, key: l.Labels.Key(), body: l.Body}
			if p.env == "" {
				p.env = l.Labels.Get(model.Environment)
			}
			select {
			case m.logTap.queue <- p:
			default:
				m.logTap.lost.Add(1)
			}
			break // a line is one input's
		}
	}
}

// RunLogInputs is the loop every Core runs: it keeps the inputs current and
// turns queued lines into events.
func (m *Module) RunLogInputs(ctx context.Context) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		m.loadLogInputs(ctx)
		for m.drainLogs(ctx) == logBatch {
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (m *Module) loadLogInputs(ctx context.Context) {
	now := m.now().UnixNano()
	if at := m.logTap.at.Load(); at != 0 && now-at < int64(logInputsFor) {
		return
	}
	list, err := m.logInputs(ctx)
	if err != nil {
		return // the last ones stay
	}
	out := []compiledInput{}
	for _, in := range list {
		t, ok := applog.TemplateByID(in.Template)
		if in.Enabled && ok {
			out = append(out, compiledInput{id: in.ID, name: in.Name, layout: t.Layout, env: in.EnvironmentID, labels: in.Labels, mapping: in.Mapping, allowed: in.Allowed})
		}
	}
	m.logTap.inputs.Store(&out)
	m.logTap.at.Store(now)
}

type inputCount struct {
	lines, events, unread int64
	line, event           time.Time
}

// drainLogs reads up to a batch of queued lines; it returns how many.
func (m *Module) drainLogs(ctx context.Context) int {
	counts := map[string]*inputCount{}
	var events []Event
	taken, now := 0, m.now().UTC()
	for taken < logBatch {
		var p pendingLine
		select {
		case p = <-m.logTap.queue:
		default:
		}
		if p.input == nil {
			break
		}
		taken++
		c := counts[p.input.id]
		if c == nil {
			c = &inputCount{}
			counts[p.input.id] = c
		}
		c.lines++
		c.line = now
		r, ok := applog.Read(p.input.layout, p.input.mapping, p.body)
		if !ok {
			c.unread++
			continue
		}
		if r.Action == "allow" && !p.input.allowed {
			continue
		}
		// An appliance whose clock is wrong must not put its events in the
		// future or the past.
		at := p.at
		if d := now.Sub(at); d < -5*time.Minute || d > 24*time.Hour {
			at = now
		}
		rule := p.input.name
		if r.Rule != "" {
			rule += ": " + printable(r.Rule, 150)
		}
		sum := sha256.Sum256([]byte(strconv.FormatInt(p.at.UnixNano(), 10) + "\x00" + p.key + "\x00" + p.body))
		events = append(events, Event{At: at, Action: r.Action, SrcIP: r.Source, DstIP: r.Destination, Port: r.Port, Proto: r.Proto, Rule: rule, EnvironmentID: p.env,
			Ref: "log:" + p.input.id + ":" + hex.EncodeToString(sum[:12])})
		c.events++
		c.event = now
	}
	if taken == 0 {
		return 0
	}
	if len(events) > 0 {
		if _, err := m.Ingest(ctx, applianceSource, events); err != nil {
			for _, c := range counts {
				c.events, c.event = 0, time.Time{}
			}
			if !errors.Is(err, ErrSourceOff) && ctx.Err() == nil {
				slog.ErrorContext(ctx, "Firewall: writing events from log inputs failed", "error", err)
			}
		}
	}
	// Lost lines are not told apart by input: the busiest one lost them.
	lost := m.logTap.lost.Swap(0)
	busiest := ""
	for _, id := range slices.Sorted(maps.Keys(counts)) {
		if busiest == "" || counts[id].lines > counts[busiest].lines {
			busiest = id
		}
	}
	for id, c := range counts {
		n := int64(0)
		if id == busiest {
			n = lost
		}
		var event *time.Time
		if !c.event.IsZero() {
			event = &c.event
		}
		if _, err := m.DB.Exec(ctx, `UPDATE fw_log_inputs SET lines=lines+$2,events=events+$3,unread=unread+$4,lost=lost+$5,last_line_at=$6,last_event_at=COALESCE($7,last_event_at) WHERE id::text=$1`,
			id, c.lines+n, c.events, c.unread, n, c.line, event); err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "Firewall: counting a log input's lines failed", "error", err)
		}
	}
	return taken
}

// ObserveLines reads the newest lines of the last day with all of the
// labels from Observe's log store, for RecentLogs.
func ObserveLines(store logql.Store) func(ctx context.Context, labels map[string]string, limit int) ([]string, error) {
	return func(ctx context.Context, labels map[string]string, limit int) ([]string, error) {
		now := time.Now()
		req := logql.Request{From: now.Add(-24 * time.Hour).UnixNano(), To: now.Add(5 * time.Minute).UnixNano(), Limit: limit}
		for _, k := range slices.Sorted(maps.Keys(labels)) {
			req.Matchers = append(req.Matchers, promql.MustMatcher(promql.MatchEqual, k, labels[k]))
		}
		page, err := store.Logs(ctx, req)
		out := make([]string, 0, len(page.Lines))
		for _, l := range page.Lines {
			out = append(out, l.Body)
		}
		return out, err
	}
}
