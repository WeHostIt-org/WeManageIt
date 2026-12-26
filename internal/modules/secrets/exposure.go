package secrets

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/secretscan"
)

// exposureSchema lists where a secret's value was found outside the place
// it is kept in. It names the place and the line, never the value.
const exposureSchema = `
CREATE TABLE secret_exposures(
 secret_id uuid NOT NULL REFERENCES secret_inventory(id) ON DELETE CASCADE, kind text NOT NULL CHECK(kind IN ('env','file','git','stack')),
 server_id text NOT NULL DEFAULT '', place text NOT NULL, detail text NOT NULL, bound boolean NOT NULL DEFAULT false,
 first_seen timestamptz NOT NULL DEFAULT now(), seen_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY(secret_id,kind,server_id,place,detail));
INSERT INTO module_migrations VALUES('secrets',7);`

// loggedSchema is migration 21: values seen in log lines.
const loggedSchema = `
ALTER TABLE secret_exposures DROP CONSTRAINT secret_exposures_kind_check;
ALTER TABLE secret_exposures ADD CONSTRAINT secret_exposures_kind_check CHECK(kind IN ('env','file','git','stack','log'));
INSERT INTO module_migrations VALUES('secrets',21);`

// Text is something Core may look for secrets in: an environment entry or a
// mounted file of a container, or a file of a Git repository.
type Text struct {
	Kind     string // env, file or git
	ServerID string
	// Place is the container or the repository, Detail the variable or
	// the path.
	Place, Detail, Body string
	// Bound: the variable gets its value from Shared Configuration.
	Bound bool
}

// Exposure is a place a secret's value was found in.
type Exposure struct {
	SecretID   string    `json:"secretId"`
	SecretName string    `json:"secretName"`
	Kind       string    `json:"kind"` // env, file, git, stack or log
	ServerID   string    `json:"serverId"`
	Place      string    `json:"place"`
	Detail     string    `json:"detail"`
	Bound      bool      `json:"bound"`
	FirstSeen  time.Time `json:"firstSeen"`
	SeenAt     time.Time `json:"seenAt"`
	// Coarse: whoever reads this may not reveal the secret alone, so the
	// detail is left out and the times are only days.
	Coarse bool `json:"coarse"`
}

// Exposures is what the last search found and when it ended.
type Exposures struct {
	Items      []Exposure `json:"items"`
	SearchedAt *time.Time `json:"searchedAt"`
	// Searching: one is running. Skipped names places it could not read.
	Searching bool     `json:"searching"`
	Skipped   []string `json:"skipped"`
}

// needle is a value to look for. Short and common ones are left out: they
// would be found where nobody put a secret.
type needle struct{ secret, value string }

const minNeedle = 8

func (m *Module) needles(ctx context.Context) ([]needle, error) {
	rows, err := m.DB.Query(ctx, `SELECT s.id::text,v.value FROM secret_inventory s JOIN stack_values v ON v.name=s.ref WHERE s.source='shared' AND s.gone_at IS NULL AND v.secret AND NOT v.reference`)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct{ ID, Sealed string }])
	if err != nil {
		return nil, err
	}
	out := []needle{}
	for _, x := range list {
		value, err := m.Vault.Open(x.Sealed)
		if err != nil {
			continue
		}
		value = strings.TrimSpace(value)
		if len(value) < minNeedle || slices.Contains(commonWords, strings.ToLower(value)) {
			continue
		}
		out = append(out, needle{x.ID, value})
	}
	return out, nil
}

// lineOf is the line of a found value, for a file.
func lineOf(body, value string) string {
	line := 1 + strings.Count(body[:strings.Index(body, value)], "\n")
	return " line " + strconv.Itoa(line)
}

// Search looks for the inventory's values where Core can read: containers'
// environment and small mounted files, Git repositories and Stacks' own
// text. What it no longer finds is removed, but for places it could not
// read this time.
func (m *Module) Search(ctx context.Context) error {
	if !m.searching.TryLock() {
		return nil
	}
	defer m.searching.Unlock()
	ctx = tenant.AsPlatform(ctx)
	began := m.now()
	needles, err := m.needles(ctx)
	if err != nil {
		return err
	}
	visit := func(t Text) {
		if t.Kind == "git" {
			if err := m.noteMentions(ctx, t, began); err != nil {
				slog.WarnContext(ctx, "Secrets: what a repository names was not recorded", "error", err)
			}
		}
		for _, n := range needles {
			if !strings.Contains(t.Body, n.value) {
				continue
			}
			detail := t.Detail
			if t.Kind != "env" {
				detail += lineOf(t.Body, n.value)
			}
			if _, err := m.DB.Exec(ctx, `INSERT INTO secret_exposures(secret_id,kind,server_id,place,detail,bound,first_seen,seen_at) VALUES($1::uuid,$2,$3,$4,$5,$6,$7,$7)
 ON CONFLICT(secret_id,kind,server_id,place,detail) DO UPDATE SET seen_at=EXCLUDED.seen_at,bound=EXCLUDED.bound`, n.secret, t.Kind, t.ServerID, t.Place, detail, t.Bound, began); err != nil {
				slog.WarnContext(ctx, "Secrets: an exposure was not recorded", "error", err)
			}
		}
	}
	skipped := []string{}
	if m.Texts != nil {
		skipped = m.Texts(ctx, visit)
	}
	if err = m.searchStacks(ctx, visit); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	_, err = m.DB.Exec(ctx, `DELETE FROM secret_exposures WHERE seen_at<$1 AND kind<>'log' AND NOT (server_id<>'' AND server_id=ANY($2) OR kind='git' AND place=ANY($2))`, began, skipped)
	if err == nil {
		_, err = m.DB.Exec(ctx, `DELETE FROM secret_mentions WHERE seen_at<$1 AND NOT repository=ANY($2)`, began, skipped)
	}
	if err == nil {
		_, err = m.DB.Exec(ctx, `INSERT INTO settings(key,value) VALUES('secrets.search',jsonb_build_object('at',now(),'skipped',to_jsonb($1::text[]))) ON CONFLICT(key) DO UPDATE SET value=EXCLUDED.value`, skipped)
	}
	return err
}

// searchStacks reads the Compose text and the environment files of Stacks:
// a value belongs in Shared Configuration, not there.
func (m *Module) searchStacks(ctx context.Context, visit func(Text)) error {
	rows, err := m.DB.Query(ctx, `SELECT s.environment_id::text,s.name,s.definition,s.configuration FROM stacks s JOIN environments e ON e.id=s.environment_id WHERE e.tenant_id=1`)
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct{ Server, Name, Definition, Configuration string }])
	if err != nil {
		return err
	}
	for _, s := range list {
		visit(Text{Kind: "stack", ServerID: s.Server, Place: s.Name, Detail: "Compose file", Body: m.unseal(s.Definition)})
		// The configuration is JSON: its line numbers mean nothing.
		for _, part := range strings.Split(m.unseal(s.Configuration), `\n`) {
			visit(Text{Kind: "stack", ServerID: s.Server, Place: s.Name, Detail: "Variables and files", Body: part})
		}
	}
	return nil
}

func (m *Module) registerExposure(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/secret-exposures", m.listExposures)
	mux.HandleFunc("POST /api/secret-exposures/search", m.searchNow)
	mux.HandleFunc("POST /api/secret-check", m.checkText)
}

var _ = platform.AuditSecrets("POST /api/secret-check", "text")

func (m *Module) listExposures(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	out, err := m.exposures(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load where secrets were found")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) exposures(ctx context.Context) (Exposures, error) {
	out := Exposures{Items: []Exposure{}, Skipped: []string{}}
	if m.searching.TryLock() {
		m.searching.Unlock()
	} else {
		out.Searching = true
	}
	s, err := m.settings(ctx, m.DB)
	if err != nil {
		return out, err
	}
	err = m.DB.QueryRow(ctx, `SELECT (value->>'at')::timestamptz,ARRAY(SELECT jsonb_array_elements_text(value->'skipped')) FROM settings WHERE key='secrets.search'`).Scan(&out.SearchedAt, &out.Skipped)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return out, err
	}
	rows, err := m.DB.Query(ctx, `SELECT x.secret_id::text,s.name,x.kind,x.server_id,x.place,x.detail,x.bound,x.first_seen,x.seen_at,s.source='shared' AND NOT s.reference,s.production FROM secret_exposures x JOIN secret_inventory s ON s.id=x.secret_id WHERE s.gone_at IS NULL ORDER BY x.bound,x.kind,x.place,s.name,x.detail LIMIT 2000`)
	if err != nil {
		return out, err
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (x Exposure, err error) {
		var held, production bool
		err = row.Scan(&x.SecretID, &x.SecretName, &x.Kind, &x.ServerID, &x.Place, &x.Detail, &x.Bound, &x.FirstSeen, &x.SeenAt, &held, &production)
		x.Coarse = !(held && mayAlone(ctx, s, production))
		return x, err
	})
	out.Items = append(out.Items, coarsened(list)...)
	return out, err
}

// coarsened leaves out what would tell that two secrets have the same value:
// both would be on the same line, or in the same log line at the same
// moment. It is left out for every secret whoever reads this may not reveal
// alone, found together with another or not, since leaving it out only then
// would tell the same. A variable bound to its secret by name says nothing.
func coarsened(list []Exposure) []Exposure {
	out := []Exposure{}
	at := map[Exposure]int{}
	for _, x := range list {
		if !x.Coarse {
			out = append(out, x)
			continue
		}
		if !x.Bound {
			x.Detail = ""
		}
		x.FirstSeen, x.SeenAt = x.FirstSeen.UTC().Truncate(24*time.Hour), x.SeenAt.UTC().Truncate(24*time.Hour)
		k := x
		k.FirstSeen, k.SeenAt = time.Time{}, time.Time{}
		i, ok := at[k]
		if !ok {
			at[k] = len(out)
			out = append(out, x)
			continue
		}
		if x.FirstSeen.Before(out[i].FirstSeen) {
			out[i].FirstSeen = x.FirstSeen
		}
		if x.SeenAt.After(out[i].SeenAt) {
			out[i].SeenAt = x.SeenAt
		}
	}
	return out
}

func (m *Module) searchNow(w http.ResponseWriter, r *http.Request) {
	if !ownAdmin(w, r) {
		return
	}
	platform.Audit(m.DB, r, "secret.search", settingsKey, "success")
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), time.Hour)
		defer cancel()
		if err := m.Search(ctx); err != nil {
			slog.WarnContext(ctx, "Secrets: the search did not finish", "error", err)
		}
	}()
	platform.JSON(w, 202, map[string]bool{"started": true})
}

// TextInput is a text about to be saved where many people read.
type TextInput struct {
	Text string `json:"text"`
}

// TextFinding says what looks like a secret in it and on which line, not
// the secret itself.
type TextFinding struct {
	Line int    `json:"line"`
	What string `json:"what"`
}

const knownSecret = "A secret from the inventory"

// knownFor is how old the values a text is checked against may be before
// an administrator's check reads them again.
const knownFor = time.Minute

// knownSet holds the inventory's strong values, in memory only.
type knownSet struct {
	at   time.Time
	list []needle
}

// RefreshKnown opens the inventory's secrets once, for every text checked
// until the next time. One that runs already is enough.
func (m *Module) RefreshKnown(ctx context.Context) error {
	if !m.knowing.TryLock() {
		return nil
	}
	defer m.knowing.Unlock()
	all, err := m.needles(tenant.AsPlatform(ctx))
	if err != nil {
		return err
	}
	list := []needle{}
	for _, n := range all {
		if len(n.value) >= 16 && weakness(n.value) == "" {
			list = append(list, n)
		}
	}
	m.known.Store(&knownSet{m.now(), list})
	return nil
}

// KeepKnown reads them again as often as the inventory is scanned. Every
// Core does, as each answers people.
func (m *Module) KeepKnown(ctx context.Context) {
	t := time.NewTimer(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		s, err := m.settings(ctx, m.DB)
		if err == nil {
			err = m.RefreshKnown(ctx)
		}
		if err != nil {
			s = defaultSettings()
			if ctx.Err() == nil {
				slog.Warn("Secrets: the values texts are checked against were not read", "error", err)
			}
		}
		t.Reset(time.Duration(s.ScanMinutes) * time.Minute)
	}
}

// checkText looks for secrets in a text before it is saved, by pattern and
// by the inventory's strong values. Weak ones are never confirmed, so
// nobody can use this to guess one. Only an administrator's check may open
// secrets; the others use what was read last.
func (m *Module) checkText(w http.ResponseWriter, r *http.Request) {
	u := platform.CurrentUser(r)
	if u.ID == "" {
		platform.Error(w, 401, "Sign in first")
		return
	}
	var in TextInput
	if !platform.Decode(w, r, &in) {
		return
	}
	out := []TextFinding{}
	add := func(at int, what string) {
		f := TextFinding{Line: 1 + strings.Count(in.Text[:at], "\n"), What: what}
		if !slices.Contains(out, f) && len(out) < 20 {
			out = append(out, f)
		}
	}
	for _, x := range secretscan.FindAll(in.Text) {
		add(x.Start, secretscan.Label(x.Kind))
	}
	// The inventory is the platform's; a tenant's people learn nothing
	// about it.
	if tenant.Of(r.Context()) == tenant.Platform && (m.Limited == nil || !m.Limited("secret-check:"+u.ID)) {
		known := m.known.Load()
		if u.Role == "admin" && notOwn(r.Context()) == "" && (known == nil || m.now().Sub(known.at) > knownFor) {
			if err := m.RefreshKnown(r.Context()); err != nil {
				platform.Error(w, 500, "Could not check the text")
				return
			}
			known = m.known.Load()
		}
		if known != nil {
			for _, n := range known.list {
				if i := strings.Index(in.Text, n.value); i >= 0 {
					add(i, knownSecret)
				}
			}
		}
	}
	platform.JSON(w, 200, out)
}

// Known is a secret of the inventory with its value, for the scan of logs
// inside this process.
type Known struct{ ID, Value string }

// KnownValues are the inventory's strong values. Weak ones are left out, so
// that nobody can write a guess to a log and learn that it was right.
func (m *Module) KnownValues(ctx context.Context) ([]Known, error) {
	known := m.known.Load()
	if known == nil || m.now().Sub(known.at) > knownFor {
		if err := m.RefreshKnown(ctx); err != nil {
			return nil, err
		}
		known = m.known.Load()
	}
	if known == nil {
		return nil, nil
	}
	out := make([]Known, len(known.list))
	for i, n := range known.list {
		out[i] = Known{n.secret, n.value}
	}
	return out, nil
}

// Logged is a secret that was in a log line.
type Logged struct {
	ID, Server, Origin string
	At                 time.Time
}

// NoteLogged lists the secrets seen in logs with the other exposures.
func (m *Module) NoteLogged(ctx context.Context, list []Logged) error {
	ctx = tenant.AsPlatform(ctx)
	for _, x := range list {
		if _, err := m.DB.Exec(ctx, `INSERT INTO secret_exposures(secret_id,kind,server_id,place,detail,first_seen,seen_at) SELECT id,'log',$2,$3,'Log line',$4,$4 FROM secret_inventory WHERE id::text=$1
 ON CONFLICT(secret_id,kind,server_id,place,detail) DO UPDATE SET seen_at=GREATEST(secret_exposures.seen_at,EXCLUDED.seen_at)`, x.ID, x.Server, or(x.Origin, "Logs"), x.At); err != nil {
			return err
		}
	}
	return nil
}

// DropLogged forgets what was seen in logs long ago, or before the secret
// got its present value.
func (m *Module) DropLogged(ctx context.Context, days int) error {
	_, err := m.DB.Exec(ctx, `DELETE FROM secret_exposures x USING secret_inventory s WHERE s.id=x.secret_id AND x.kind='log' AND (x.seen_at<$1 OR x.seen_at<s.changed_at)`, m.now().Add(-time.Duration(days)*24*time.Hour))
	return err
}
