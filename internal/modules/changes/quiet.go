package changes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"wemanageit/internal/maintenance"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/plaintext"
	"wemanageit/internal/platform"
)

// Quiet times are freeze windows that a plugin's service asks for, such as
// while an event is live. The plugin only says when. An administrator says,
// in a rule per connection, which Servers that is about and what it holds
// back. Each becomes a freeze window of its own that nobody edits by hand,
// so the gate, overrides, approvals, the ledger and the calendar treat it as
// any other.
const quietSchema = `CREATE TABLE change_quiet_rules(plugin text NOT NULL,connection text NOT NULL,name text NOT NULL,enabled boolean NOT NULL,
 servers uuid[] NOT NULL DEFAULT '{}',lead_minutes integer NOT NULL,hold_hours integer NOT NULL,
 applies_to text NOT NULL CHECK(applies_to IN ('all','automatic')),allow_override boolean NOT NULL,
 tried_at timestamptz,read_at timestamptz,problem text NOT NULL DEFAULT '',
 version integer NOT NULL DEFAULT 1,updated_by text NOT NULL,updated_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(plugin,connection));
ALTER TABLE change_freezes ADD COLUMN quiet_plugin text NOT NULL DEFAULT '',ADD COLUMN quiet_connection text NOT NULL DEFAULT '',ADD COLUMN quiet_window text NOT NULL DEFAULT '';
CREATE UNIQUE INDEX change_freezes_quiet ON change_freezes(quiet_plugin,quiet_connection,quiet_window) WHERE quiet_plugin<>'';
INSERT INTO module_migrations VALUES('changes',4);`

const (
	quietEvery = 5 * time.Minute
	// quietAnswer is how long a service may take to answer.
	quietAnswer = 30 * time.Second
	// maxQuiet is how many quiet times one connection may ask for, and
	// quietAhead and quietLongest how far ahead and how long.
	maxQuiet     = 50
	quietAhead   = 366 * 24 * time.Hour
	quietLongest = 31 * 24 * time.Hour
)

// QuietSource is a plugin connection that says when Servers are to be left
// alone.
type QuietSource struct {
	Plugin     string `json:"plugin"`
	Connection string `json:"connection"`
	// Name is the plugin's and the connection's, for people.
	Name string `json:"name"`
}

// QuietRule is what an administrator decided for one source.
type QuietRule struct {
	Plugin     string `json:"plugin"`
	Connection string `json:"connection"`
	Enabled    bool   `json:"enabled"`
	// Servers are the ones to leave alone.
	Servers []string `json:"servers"`
	// LeadMinutes is how long before the time itself it starts.
	LeadMinutes int `json:"leadMinutes"`
	// HoldHours is how long a quiet time that is on lasts after the last
	// answer of the service, at least until its planned end.
	HoldHours int    `json:"holdHours"`
	AppliesTo string `json:"appliesTo"`
	// AllowOverride lets people override with a reason.
	AllowOverride bool `json:"allowOverride"`
	// Version is 0 while there is no rule yet.
	Version int `json:"version"`
}

// QuietState is a source's rule and what came of it.
type QuietState struct {
	Rule QuietRule `json:"rule"`
	// ReadAt is when the service last answered, and Problem why it did not
	// since.
	ReadAt  *time.Time `json:"readAt,omitempty"`
	Problem string     `json:"problem,omitempty"`
	Times   []Freeze   `json:"times"`
	// Waiting are the planned changes the quiet times hold back.
	Waiting []Planned `json:"waiting"`
	// CanChange says whether the reader may save the rule.
	CanChange bool `json:"canChange"`
}

// quietTime is one answer of a plugin.
type quietTime struct {
	ID    string    `json:"id"`
	Title string    `json:"title"`
	From  time.Time `json:"from"`
	To    time.Time `json:"to"`
	// Now says it is on whatever the times say, until it is left out or
	// this is false.
	Now bool `json:"now"`
}

// parseQuiet reads what a plugin answered: a list of times. An answer that
// is not one is refused as a whole, so a mistake never ends a quiet time.
func parseQuiet(raw json.RawMessage, now time.Time) ([]quietTime, error) {
	var list []quietTime
	if string(raw) == "null" || json.Unmarshal(raw, &list) != nil {
		return nil, errors.New("The plugin did not answer with a list of quiet times")
	}
	if len(list) > maxQuiet {
		return nil, fmt.Errorf("The plugin asks for more than %d quiet times", maxQuiet)
	}
	seen := map[string]bool{}
	for i := range list {
		q := &list[i]
		q.Title = strings.TrimSpace(q.Title)
		switch {
		case q.ID == "" || len(q.ID) > 100 || plaintext.Control(q.ID, false) || seen[q.ID]:
			return nil, errors.New("Every quiet time needs an id of its own of up to 100 characters")
		case q.Title == "" || utf8.RuneCountInString(q.Title) > 150 || plaintext.Control(q.Title, false):
			return nil, errors.New("Every quiet time needs a title of up to 150 characters")
		case !q.To.After(q.From) || q.To.Sub(q.From) > quietLongest:
			return nil, errors.New("A quiet time ends after it starts, and lasts up to 31 days")
		case q.From.After(now.Add(quietAhead)):
			return nil, errors.New("A quiet time starts within a year")
		}
		seen[q.ID] = true
	}
	return list, nil
}

// window is when a quiet time holds changes back under a rule; false when it
// is over. One that is on now lasts as long as the rule holds without an
// answer, and every answer moves that on.
func (q quietTime) window(rule QuietRule, now time.Time) (from, to time.Time, ok bool) {
	from, to = q.From.Add(-time.Duration(rule.LeadMinutes)*time.Minute), q.To
	if q.Now {
		if held := now.Add(time.Duration(rule.HoldHours) * time.Hour).Truncate(time.Hour).Add(time.Hour); held.After(to) {
			to = held
		}
		if from.After(now) {
			from = now.Truncate(time.Minute)
		}
	}
	return from.UTC(), to.UTC(), to.After(now)
}

func (r *QuietRule) validate() error {
	if r.Servers == nil {
		r.Servers = []string{}
	}
	switch {
	case r.Enabled && len(r.Servers) == 0:
		return errors.New("Choose the Servers to leave alone")
	case len(r.Servers) > 500:
		return errors.New("Choose up to 500 Servers")
	case r.LeadMinutes < 0 || r.LeadMinutes > 7*24*60:
		return errors.New("It starts up to 7 days before")
	case r.HoldHours < 1 || r.HoldHours > 72:
		return errors.New("Without an answer it lasts 1 to 72 hours")
	case !slices.Contains([]string{"all", "automatic"}, r.AppliesTo):
		return errors.New("Applies to is all or automatic")
	}
	for _, id := range r.Servers {
		if !uuidPattern.MatchString(id) {
			return errors.New("Servers are named by their IDs")
		}
	}
	return nil
}

func (m *Module) quietSource(ctx context.Context, plugin, connection string) (QuietSource, bool, error) {
	if m.QuietSources == nil {
		return QuietSource{}, false, nil
	}
	list, err := m.QuietSources(ctx)
	for _, s := range list {
		if s.Plugin == plugin && s.Connection == connection {
			return s, true, err
		}
	}
	return QuietSource{}, false, err
}

const quietColumns = `plugin,connection,enabled,servers::text[],lead_minutes,hold_hours,applies_to,allow_override,version`

func scanQuiet(row pgx.Row, more ...any) (QuietRule, error) {
	var q QuietRule
	err := row.Scan(append([]any{&q.Plugin, &q.Connection, &q.Enabled, &q.Servers, &q.LeadMinutes, &q.HoldHours, &q.AppliesTo, &q.AllowOverride, &q.Version}, more...)...)
	return q, err
}

// quiet shows a connection's rule, its quiet times and what waits for them.
func (m *Module) quiet(w http.ResponseWriter, r *http.Request) {
	m.respondQuiet(w, r, r.URL.Query().Get("plugin"), r.URL.Query().Get("connection"))
}

func (m *Module) respondQuiet(w http.ResponseWriter, r *http.Request, plugin, connection string) {
	ctx, u, now := r.Context(), platform.CurrentUser(r), m.now()
	if _, there, err := m.quietSource(ctx, plugin, connection); err != nil {
		platform.Error(w, 500, "Could not load the quiet times")
		return
	} else if !there {
		platform.Error(w, 404, "That connection has no quiet times")
		return
	}
	out := QuietState{Times: []Freeze{}, Waiting: []Planned{}, CanChange: u.Role == "admin"}
	var err error
	out.Rule, err = scanQuiet(m.DB.QueryRow(ctx, `SELECT `+quietColumns+`,read_at,problem FROM change_quiet_rules WHERE plugin=$1 AND connection=$2`, plugin, connection), &out.ReadAt, &out.Problem)
	if errors.Is(err, pgx.ErrNoRows) {
		out.Rule = QuietRule{Plugin: plugin, Connection: connection, Servers: []string{}, LeadMinutes: 120, HoldHours: 6, AppliesTo: "all", AllowOverride: true}
	} else if err != nil {
		platform.Error(w, 500, "Could not load the quiet times")
		return
	}
	cal, all, err := m.build(ctx, u, now, now.AddDate(0, 0, 60), filter{}, func(s string) bool { return s == "planned" })
	if err != nil {
		platform.Error(w, 500, "Could not load the quiet times")
		return
	}
	mine := map[string]bool{}
	for _, f := range all {
		if f.Quiet != nil && f.Quiet.Plugin == plugin && f.Quiet.Connection == connection {
			mine[f.ID] = true
			if u.Role != "admin" {
				f.Scope.Servers = m.readable(ctx, u, "server", f.Scope.Servers)
			}
			out.Times = append(out.Times, f)
		}
	}
	slices.SortFunc(out.Times, func(a, b Freeze) int { return a.Schedule.Starts.Compare(*b.Schedule.Starts) })
	for _, p := range cal.Planned {
		if len(out.Waiting) < 100 && slices.ContainsFunc(p.Freezes, func(f FreezeRef) bool { return mine[f.ID] }) {
			out.Waiting = append(out.Waiting, p)
		}
	}
	if u.Role != "admin" {
		out.Rule.Servers, out.Problem = m.readable(ctx, u, "server", out.Rule.Servers), ""
	}
	platform.JSON(w, 200, out)
}

// saveQuiet saves a connection's rule and asks its service at once.
func (m *Module) saveQuiet(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in QuietRule
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	s, there, err := m.quietSource(ctx, in.Plugin, in.Connection)
	if err != nil {
		platform.Error(w, 500, "Could not save the quiet times")
		return
	}
	if !there {
		platform.Error(w, 404, "That connection has no quiet times")
		return
	}
	conflict := errors.New("conflict")
	err = m.write(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `INSERT INTO change_quiet_rules AS q(plugin,connection,name,enabled,servers,lead_minutes,hold_hours,applies_to,allow_override,updated_by)
 SELECT $1,$2,$3,$4,$5::uuid[],$6,$7,$8,$9,$10 WHERE $11=0 OR EXISTS(SELECT 1 FROM change_quiet_rules WHERE plugin=$1 AND connection=$2)
 ON CONFLICT(plugin,connection) DO UPDATE SET name=$3,enabled=$4,servers=$5::uuid[],lead_minutes=$6,hold_hours=$7,applies_to=$8,allow_override=$9,updated_by=$10,updated_at=now(),tried_at=NULL,version=q.version+1 WHERE q.version=$11`,
			in.Plugin, in.Connection, s.Name, in.Enabled, in.Servers, in.LeadMinutes, in.HoldHours, in.AppliesTo, in.AllowOverride, actorName(platform.CurrentUser(r)), in.Version)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return conflict
		}
		// What the rule says about the windows there are holds from now on,
		// whether the service answers or not.
		if err = m.applyQuiet(ctx, tx, in); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "change.quiet.save", in.Plugin+"/"+in.Connection, "success", nil,
			map[string]any{"enabled": in.Enabled, "servers": in.Servers, "leadMinutes": in.LeadMinutes, "holdHours": in.HoldHours, "appliesTo": in.AppliesTo, "allowOverride": in.AllowOverride})
	})
	if errors.Is(err, conflict) {
		platform.Error(w, 409, "Someone else changed these quiet times; reload them")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the quiet times")
		return
	}
	if in.Enabled {
		if err = m.readQuiet(ctx, in.Plugin, in.Connection); err != nil {
			slog.ErrorContext(ctx, "Quiet times: the first read failed", "plugin", in.Plugin, "error", err)
		}
	}
	// The leader's ticker raises and closes the alerts, within a minute.
	_ = live.Publish(ctx, m.DB, "/changes/freezes")
	m.respondQuiet(w, r, in.Plugin, in.Connection)
}

// SyncQuiet asks every service whose turn it is, and ends quiet times whose
// connection is gone or whose rule is off.
func (m *Module) SyncQuiet(ctx context.Context) error {
	if _, err := m.DB.Exec(ctx, `UPDATE change_freezes f SET archived_at=now(),archived_by=created_by,updated_at=now(),version=f.version+1 FROM change_quiet_rules r
 WHERE f.quiet_plugin=r.plugin AND f.quiet_connection=r.connection AND f.quiet_plugin<>'' AND f.archived_at IS NULL AND NOT r.enabled`); err != nil {
		return err
	}
	if m.QuietSources == nil {
		return nil
	}
	sources, err := m.QuietSources(ctx)
	if err != nil {
		return err
	}
	rows, err := m.DB.Query(ctx, `SELECT plugin,connection,COALESCE(tried_at,'epoch') FROM change_quiet_rules WHERE enabled`)
	if err != nil {
		return err
	}
	type due struct {
		plugin, connection string
		tried              time.Time
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (d due, err error) {
		return d, r.Scan(&d.plugin, &d.connection, &d.tried)
	})
	if err != nil {
		return err
	}
	for _, d := range list {
		if !slices.ContainsFunc(sources, func(s QuietSource) bool { return s.Plugin == d.plugin && s.Connection == d.connection }) {
			err = errors.Join(err, m.endQuiet(ctx, m.DB, d.plugin, d.connection, []string{}))
		} else if m.now().Sub(d.tried) >= quietEvery {
			err = errors.Join(err, m.readQuiet(ctx, d.plugin, d.connection))
		}
	}
	return err
}

type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// endQuiet archives a connection's quiet times but those to keep.
func (m *Module) endQuiet(ctx context.Context, q execer, plugin, connection string, keep []string) error {
	_, err := q.Exec(ctx, `UPDATE change_freezes SET archived_at=now(),archived_by=created_by,updated_at=now(),version=version+1
 WHERE quiet_plugin=$1 AND quiet_connection=$2 AND archived_at IS NULL AND NOT quiet_window=ANY($3)`, plugin, connection, keep)
	return err
}

// DropQuiet forgets the rules of a plugin that is uninstalled and ends their
// quiet times, so that installing it again starts without Servers.
func (m *Module) DropQuiet(ctx context.Context, plugin string) error {
	return pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		// The rules first: a read of the service that is under way waits
		// here, and then finds none.
		if _, err := tx.Exec(ctx, `DELETE FROM change_quiet_rules WHERE plugin=$1`, plugin); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE change_freezes SET archived_at=now(),archived_by=created_by,updated_at=now(),version=version+1 WHERE quiet_plugin=$1 AND archived_at IS NULL`, plugin)
		return err
	})
}

// applyQuiet makes the quiet times there are follow a rule just saved: they
// end when it is off, and otherwise take its Servers, what it holds back and
// whether people may override. When they start and end waits for the next
// answer.
func (m *Module) applyQuiet(ctx context.Context, tx pgx.Tx, rule QuietRule) error {
	if !rule.Enabled {
		return m.endQuiet(ctx, tx, rule.Plugin, rule.Connection, []string{})
	}
	f := defaults().Freeze
	f.Scope, f.Override.Allowed = Scope{Servers: rule.Servers}, rule.AllowOverride
	_, scope, _, over := marshal(f)
	_, err := tx.Exec(ctx, `UPDATE change_freezes SET scope=$3,applies_to=$4,override=$5,updated_at=now(),version=version+1
 WHERE quiet_plugin=$1 AND quiet_connection=$2 AND archived_at IS NULL AND (scope,applies_to,override) IS DISTINCT FROM ($3::jsonb,$4,$5::jsonb)`,
		rule.Plugin, rule.Connection, scope, rule.AppliesTo, over)
	return err
}

// readQuiet asks one service for its quiet times and makes its freeze
// windows say the same. Only the rule's row is locked, and only after the
// service answered.
func (m *Module) readQuiet(ctx context.Context, plugin, connection string) error {
	var times []quietTime
	raw, asked := json.RawMessage(nil), errors.New("There is no way to ask")
	if m.QuietTimes != nil {
		limited, cancel := context.WithTimeout(ctx, quietAnswer)
		raw, asked = m.QuietTimes(limited, plugin, connection)
		cancel()
		if asked == nil {
			times, asked = parseQuiet(raw, m.now())
		}
	}
	now := m.now()
	return m.write(ctx, func(tx pgx.Tx) error {
		var name string
		rule, err := scanQuiet(tx.QueryRow(ctx, `SELECT `+quietColumns+`,name FROM change_quiet_rules WHERE plugin=$1 AND connection=$2 FOR UPDATE`, plugin, connection), &name)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if !rule.Enabled {
			return m.endQuiet(ctx, tx, plugin, connection, []string{})
		}
		if asked != nil {
			problem := asked.Error()
			if utf8.RuneCountInString(problem) > 300 {
				problem = string([]rune(problem)[:300])
			}
			if _, err = tx.Exec(ctx, `UPDATE change_quiet_rules SET tried_at=$3,problem=$4 WHERE plugin=$1 AND connection=$2`, plugin, connection, now, problem); err != nil {
				return err
			}
			// What was asked for stays, and ends by itself: a time that is
			// on lasts no longer than HoldHours after the last answer or
			// its planned end.
			return nil
		}
		keep := []string{}
		for _, q := range times {
			from, to, on := q.window(rule, now)
			if !on {
				continue
			}
			keep = append(keep, q.ID)
			f := defaults().Freeze
			f.Title, f.AppliesTo, f.Override.Allowed = q.Title, rule.AppliesTo, rule.AllowOverride
			f.Description = "A quiet time that " + name + " asked for."
			f.Scope = Scope{Servers: rule.Servers}
			f.Schedule = maintenance.Schedule{Strategy: "single", Active: true, Timezone: "UTC", Starts: &from, Ends: &to}
			if err = f.validate(); err != nil {
				return err
			}
			sched, scope, appr, over := marshal(f)
			if _, err = tx.Exec(ctx, `INSERT INTO change_freezes AS f(id,title,description,schedule,scope,classes,applies_to,mode,deferred,approval,override,enabled,created_by,updated_by,quiet_plugin,quiet_connection,quiet_window)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,true,$12,$12,$13,$14,$15)
 ON CONFLICT(quiet_plugin,quiet_connection,quiet_window) WHERE quiet_plugin<>'' DO UPDATE SET title=$2,description=$3,schedule=$4,scope=$5,classes=$6,applies_to=$7,mode=$8,deferred=$9,approval=$10,override=$11,
 enabled=true,archived_at=NULL,archived_by='',updated_by=$12,updated_at=now(),version=f.version+1
 WHERE f.archived_at IS NOT NULL OR (f.title,f.schedule,f.scope,f.applies_to,f.override) IS DISTINCT FROM ($2,$4::jsonb,$5::jsonb,$7,$11::jsonb)`,
				platform.ID(), f.Title, f.Description, sched, scope, f.Classes, f.AppliesTo, f.Mode, f.Deferred, appr, over, name, plugin, connection, q.ID); err != nil {
				return err
			}
		}
		if err = m.endQuiet(ctx, tx, plugin, connection, keep); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE change_quiet_rules SET tried_at=$3,read_at=$3,problem='' WHERE plugin=$1 AND connection=$2`, plugin, connection, now)
		return err
	})
}

// QuietOn is a quiet time that is on.
type QuietOn struct {
	Title string
	Until time.Time
}

// QuietServers are the Servers an administrator chose for a connection,
// whether its quiet times are turned on or not, and the one that is on and
// ends last.
func (m *Module) QuietServers(ctx context.Context, plugin, connection string) (servers []string, on *QuietOn, err error) {
	err = m.DB.QueryRow(ctx, `SELECT servers::text[] FROM change_quiet_rules WHERE plugin=$1 AND connection=$2`, plugin, connection).Scan(&servers)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	rows, err := m.DB.Query(ctx, `SELECT title,(schedule->>'starts')::timestamptz,(schedule->>'ends')::timestamptz FROM change_freezes WHERE quiet_plugin=$1 AND quiet_connection=$2 AND archived_at IS NULL AND enabled`, plugin, connection)
	if err != nil {
		return nil, nil, err
	}
	var title string
	var from, to time.Time
	now := m.now()
	_, err = pgx.ForEachRow(rows, []any{&title, &from, &to}, func() error {
		if !from.After(now) && to.After(now) && (on == nil || to.After(on.Until)) {
			on = &QuietOn{Title: title, Until: to}
		}
		return nil
	})
	return servers, on, err
}
