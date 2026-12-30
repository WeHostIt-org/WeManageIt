package secanalytics

// Differences of configuration files, and choices for a group of Servers.
//
// File integrity never reads a file's contents beyond hashing it, with one
// exception that takes two switches: an administrator allows differences
// for the installation, and someone turns them on for a Server or a group.
// The agent then sends the text of the few files on a fixed list
// (agentprotocol.FIMTextPaths) with everything that looks like a secret
// already masked. Core keeps the last text of each file to compare the
// next one with, and each change keeps its difference. Turning either
// switch off deletes the texts kept.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/fwrules"
	"wemanageit/internal/modules/firewall"
	"wemanageit/internal/platform"
)

const fimDiffSchema = `
ALTER TABLE fim_hosts ADD COLUMN diffs boolean NOT NULL DEFAULT false;
ALTER TABLE fim_hosts ADD COLUMN group_id uuid;
ALTER TABLE fim_changes ADD COLUMN diff jsonb;
CREATE TABLE fim_texts(
 environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE, path text NOT NULL,
 sha256 text NOT NULL, text text NOT NULL, seen_at timestamptz NOT NULL, PRIMARY KEY(environment_id, path));
CREATE TABLE fim_groups(
 group_id uuid PRIMARY KEY, config jsonb NOT NULL, version integer NOT NULL, updated_at timestamptz NOT NULL, updated_by text NOT NULL);
INSERT INTO module_migrations VALUES('secanalytics',8);`

const (
	fimDiffLines   = 400
	fimDiffLine    = 500
	fimDiffContext = 3
)

// FIMDiff is what changed in a configuration file, secrets masked. Op of a
// line is " ", "+", "-" or "@" for a stretch left out.
type FIMDiff struct {
	Lines []fwrules.DiffLine `json:"lines"`
	// OnlyMasked says that the file changed and its masked text did not:
	// the difference is in what is hidden.
	OnlyMasked bool `json:"onlyMasked"`
	// Truncated says that lines were left out at the end.
	Truncated bool `json:"truncated"`
}

func diffTexts(before, after string) FIMDiff {
	out := FIMDiff{Lines: []fwrules.DiffLine{}, OnlyMasked: before == after}
	if out.OnlyMasked {
		return out
	}
	all := fwrules.Diff(before, after)
	keep := make([]bool, len(all))
	for i, l := range all {
		if l.Op != " " {
			for j := max(0, i-fimDiffContext); j <= min(len(all)-1, i+fimDiffContext); j++ {
				keep[j] = true
			}
		}
	}
	skipped := 0
	gap := func() {
		if skipped > 0 {
			out.Lines = append(out.Lines, fwrules.DiffLine{Op: "@", Text: strconv.Itoa(skipped)})
		}
		skipped = 0
	}
	for i, l := range all {
		if !keep[i] {
			skipped++
			continue
		}
		gap()
		if len(out.Lines) >= fimDiffLines {
			out.Truncated = true
			return out
		}
		if r := []rune(l.Text); len(r) > fimDiffLine {
			l.Text = string(r[:fimDiffLine]) + "…"
		}
		out.Lines = append(out.Lines, l)
	}
	gap()
	return out
}

// diffsOn says whether a Server's texts may be kept: allowed for the
// installation and turned on for the Server.
func diffsOn(ctx context.Context, q querier, env string) (bool, error) {
	s, err := readFIMSettings(ctx, q)
	if err != nil || !s.Diffs {
		return false, err
	}
	var on bool
	err = q.QueryRow(ctx, `SELECT enabled AND diffs FROM fim_hosts WHERE environment_id::text=$1`, env).Scan(&on)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return on, err
}

// applyTexts returns the difference of each changed path a scan sent the
// text of, and keeps the new texts. changed names the paths with the hash
// they had before and the one they have now.
func (m *Module) applyTexts(ctx context.Context, tx pgx.Tx, env string, first bool, changed map[string][2]string, res agentprotocol.FIMScan) (map[string]string, error) {
	out := map[string]string{}
	// Read again, now: a scan that began before someone turned differences
	// off keeps nothing.
	on, err := diffsOn(ctx, tx, env)
	if err != nil || !on {
		return out, err
	}
	kept := map[string]agentprotocol.FIMText{}
	rows, err := tx.Query(ctx, `SELECT path,sha256,text FROM fim_texts WHERE environment_id::text=$1`, env)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var t agentprotocol.FIMText
		if err = rows.Scan(&t.Path, &t.SHA256, &t.Text); err != nil {
			rows.Close()
			return nil, err
		}
		kept[t.Path] = t
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	now := map[string]agentprotocol.FIMText{}
	size := 0
	for _, t := range res.Texts {
		// What an agent sends is checked here too: only listed files, within
		// the caps, and text the database can hold.
		if !agentprotocol.FIMTextPath(t.Path) || len(t.Text) > 2*agentprotocol.FIMMaxTextBytes || len(now) >= agentprotocol.FIMMaxTexts ||
			size+len(t.Text) > agentprotocol.FIMMaxTextsMB<<20 || !validText(t.Text) {
			continue
		}
		size += len(t.Text)
		now[t.Path] = t
	}
	if !first {
		for p, h := range changed {
			before, had := kept[p]
			after, has := now[p]
			// A text belongs to the state its hash names; without both sides
			// there is nothing to compare.
			if h[0] != "" && (!had || before.SHA256 != h[0]) || h[1] != "" && (!has || after.SHA256 != h[1]) || h[0] == h[1] {
				continue
			}
			b, _ := json.Marshal(diffTexts(before.Text, after.Text))
			out[p] = string(b)
		}
	}
	at := m.now().UTC()
	for p, t := range now {
		if kept[p] == t {
			continue
		}
		if _, err = tx.Exec(ctx, `INSERT INTO fim_texts(environment_id,path,sha256,text,seen_at) VALUES($1::uuid,$2,$3,$4,$5)
 ON CONFLICT(environment_id,path) DO UPDATE SET sha256=EXCLUDED.sha256,text=EXCLUDED.text,seen_at=EXCLUDED.seen_at`, env, p, t.SHA256, t.Text, at); err != nil {
			return nil, err
		}
	}
	gone := []string{}
	for p := range kept {
		if _, ok := now[p]; !ok && res.Complete {
			gone = append(gone, p)
		}
	}
	if len(gone) > 0 {
		if _, err = tx.Exec(ctx, `DELETE FROM fim_texts WHERE environment_id::text=$1 AND path = ANY($2)`, env, gone); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// fimChangeDiff answers one change's difference. A configuration file says
// more about a Server than a hash does, so it takes the same access as
// changing the Server.
func (m *Module) fimChangeDiff(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		platform.Error(w, 404, "That change is not there any more")
		return
	}
	sc, err := m.scopeOf(ctx, u)
	if err != nil {
		platform.Error(w, 500, "Could not read the difference")
		return
	}
	var env string
	var raw []byte
	err = m.DB.QueryRow(ctx, `SELECT environment_id::text,COALESCE(diff,'null') FROM fim_changes WHERE id=$1 AND environment_id::text = ANY($2)`, id, sc.Envs).Scan(&env, &raw)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		platform.Error(w, 404, "That change is not there any more")
		return
	case err != nil:
		platform.Error(w, 500, "Could not read the difference")
		return
	case !m.mayChangeServer(ctx, u, env):
		platform.Error(w, 403, "Seeing what changed inside a file needs write access to its Server")
		return
	}
	var d *FIMDiff
	if json.Unmarshal(raw, &d) != nil || d == nil {
		platform.Error(w, 404, "No difference was kept for this change")
		return
	}
	platform.JSON(w, 200, d)
}

func (m *Module) fimTextPaths(w http.ResponseWriter, _ *http.Request) {
	platform.JSON(w, 200, agentprotocol.FIMTextPaths())
}

// FIMGroup is a group of Servers and what is watched on those of its
// Servers that have no choice of their own. Config is nil until chosen.
type FIMGroup struct {
	ID      string     `json:"id"`
	Name    string     `json:"name"`
	Servers int        `json:"servers"`
	Own     int        `json:"own"`
	Config  *FIMConfig `json:"config"`
}

// fimGroupsFor lists the groups whose every Server the caller may change;
// an empty group is for administrators.
func (m *Module) fimGroupsFor(ctx context.Context, u platform.User) ([]firewall.HostGroup, error) {
	if m.HostGroups == nil {
		return nil, nil
	}
	list, err := m.HostGroups(ctx)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(slices.Clone(list), func(g firewall.HostGroup) bool {
		if len(g.Servers) == 0 {
			return !realAdmin(ctx, u)
		}
		return slices.ContainsFunc(g.Servers, func(env string) bool { return !m.mayChangeServer(ctx, u, env) })
	}), nil
}

func (m *Module) listFIMGroups(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	out := []FIMGroup{}
	if !m.mayFIM(ctx, u) {
		platform.JSON(w, 200, out)
		return
	}
	list, err := m.fimGroupsFor(ctx, u)
	if err != nil {
		platform.Error(w, 500, "Could not list the groups")
		return
	}
	for _, g := range list {
		x := FIMGroup{ID: g.ID, Name: g.Name, Servers: len(g.Servers)}
		c, err := readFIMGroup(ctx, m.DB, g.ID)
		if err == nil && c.Version > 0 {
			x.Config = &c
		}
		if err == nil {
			err = m.DB.QueryRow(ctx, `SELECT count(*) FROM fim_hosts WHERE environment_id::text = ANY($1) AND version>0 AND group_id IS NULL`, g.Servers).Scan(&x.Own)
		}
		if err != nil {
			platform.Error(w, 500, "Could not list the groups")
			return
		}
		out = append(out, x)
	}
	platform.JSON(w, 200, out)
}

func readFIMGroup(ctx context.Context, q querier, id string) (FIMConfig, error) {
	c := defaultFIM("")
	var raw []byte
	var version int
	var by string
	var at time.Time
	err := q.QueryRow(ctx, `SELECT config,version,updated_at,updated_by FROM fim_groups WHERE group_id::text=$1`, id).Scan(&raw, &version, &at, &by)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err = json.Unmarshal(raw, &c); err != nil {
		return c, err
	}
	c.Version, c.UpdatedAt, c.UpdatedBy, c.GroupID = version, &at, by, id
	return c, nil
}

// changeFIMGroup saves (PUT) or forgets (DELETE) what is watched on a
// group's Servers, and brings its Servers in line at once.
func (m *Module) changeFIMGroup(w http.ResponseWriter, r *http.Request) {
	ctx, u, id := r.Context(), platform.CurrentUser(r), r.PathValue("id")
	if !m.mayFIM(ctx, u) {
		platform.Error(w, 403, "Choosing what is watched on a group needs the File Integrity Collection right or an administrator")
		return
	}
	forget := r.Method == http.MethodDelete
	in := FIMConfig{}
	if forget {
		in.Version, _ = strconv.Atoi(r.URL.Query().Get("version"))
	} else {
		if !decode(w, r, 32<<10, &in) {
			return
		}
		in.normalize()
		if err := in.validate(); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
	}
	groups, err := m.fimGroupsFor(ctx, u)
	if err != nil {
		platform.Error(w, 500, "Could not save")
		return
	}
	if !slices.ContainsFunc(groups, func(g firewall.HostGroup) bool { return g.ID == id }) {
		platform.Error(w, 403, "Choosing what is watched on a group needs write access to every Server in it")
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save")
		return
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.fim.groups'))`); err != nil {
		platform.Error(w, 500, "Could not save")
		return
	}
	before, err := readFIMGroup(ctx, tx, id)
	if err != nil {
		platform.Error(w, 500, "Could not save")
		return
	}
	if before.Version != in.Version {
		platform.Error(w, 409, "What is watched on this group changed since you opened it; reload and try again")
		return
	}
	now := m.now().UTC()
	var after any
	if forget {
		_, err = tx.Exec(ctx, `DELETE FROM fim_groups WHERE group_id::text=$1`, id)
	} else {
		in.EnvironmentID, in.GroupID, in.Version, in.UpdatedBy, in.UpdatedAt = "", id, in.Version+1, u.Username, &now
		after = in
		_, err = tx.Exec(ctx, `INSERT INTO fim_groups(group_id,config,version,updated_at,updated_by) VALUES($1::uuid,$2,$3,$4,$5)
 ON CONFLICT(group_id) DO UPDATE SET config=EXCLUDED.config,version=EXCLUDED.version,updated_at=EXCLUDED.updated_at,updated_by=EXCLUDED.updated_by`,
			id, mustJSON(in), in.Version, now, in.UpdatedBy)
	}
	if err != nil {
		platform.Error(w, 500, "Could not save")
		return
	}
	if err = platform.AuditTx(ctx, tx, r, "fim.group", id, "success", before, after); err != nil || tx.Commit(ctx) != nil {
		platform.Error(w, 500, "Could not save")
		return
	}
	if err = m.syncFIMGroups(ctx); err != nil {
		platform.Error(w, 500, "Saved, but its Servers could not be brought in line yet; that is tried again every minute")
		return
	}
	if forget {
		w.WriteHeader(204)
		return
	}
	platform.JSON(w, 200, in)
}

// followFIMGroup drops a Server's own choice, so its group's holds again,
// or nothing is watched when no group has one.
func (m *Module) followFIMGroup(w http.ResponseWriter, r *http.Request) {
	ctx, u, env := r.Context(), platform.CurrentUser(r), r.PathValue("id")
	if !m.mayFIM(ctx, u) || !m.mayChangeServer(ctx, u, env) {
		platform.Error(w, 403, "Choosing what is watched on a Server needs write access to it and the File Integrity Collection right, or an administrator")
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not save")
		return
	}
	defer tx.Rollback(ctx)
	before, err := readFIMLocked(ctx, tx, env)
	if err != nil {
		platform.Error(w, 500, "Could not save")
		return
	}
	if v, _ := strconv.Atoi(r.URL.Query().Get("version")); v != before.Version {
		platform.Error(w, 409, "What is watched on this Server changed since you opened it; reload and try again")
		return
	}
	if before.GroupID == "" {
		if err = forgetFIM(ctx, tx, env); err == nil {
			err = platform.AuditTx(ctx, tx, r, "fim.collect", env, "success", before, nil)
		}
	}
	if err != nil || tx.Commit(ctx) != nil || m.syncFIMGroups(ctx) != nil {
		platform.Error(w, 500, "Could not save")
		return
	}
	m.getFIM(w, r)
}

func readFIMLocked(ctx context.Context, tx pgx.Tx, env string) (FIMConfig, error) {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.fim.scan:' || $1))`, env); err != nil {
		return FIMConfig{}, err
	}
	return readFIM(ctx, tx, env)
}

// forgetFIM returns a Server to where it was before anyone chose anything.
// Its recorded changes stay.
func forgetFIM(ctx context.Context, tx pgx.Tx, env string) error {
	for _, q := range []string{`DELETE FROM fim_baselines WHERE environment_id::text=$1`, `DELETE FROM fim_texts WHERE environment_id::text=$1`,
		`DELETE FROM fim_hosts WHERE environment_id::text=$1`} {
		if _, err := tx.Exec(ctx, q, env); err != nil {
			return err
		}
	}
	return nil
}

// syncFIMGroups gives each Server without a choice of its own that of its
// group, and takes it away when it leaves. A Server in several groups with
// a choice follows the one chosen first.
func (m *Module) syncFIMGroups(ctx context.Context) error {
	if m.HostGroups == nil {
		return nil
	}
	var any bool
	if err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM fim_groups) OR EXISTS(SELECT 1 FROM fim_hosts WHERE group_id IS NOT NULL)`).Scan(&any); err != nil || !any {
		return err
	}
	groups, err := m.HostGroups(ctx)
	if err != nil {
		return err
	}
	byID := map[string][]string{}
	ids := []string{}
	for _, g := range groups {
		byID[g.ID] = g.Servers
		ids = append(ids, g.ID)
	}
	if _, err = m.DB.Exec(ctx, `DELETE FROM fim_groups WHERE NOT (group_id::text = ANY($1))`, ids); err != nil {
		return err
	}
	chosen, err := m.texts(ctx, `SELECT group_id::text FROM fim_groups ORDER BY group_id`)
	if err != nil {
		return err
	}
	eligible, err := m.texts(ctx, `SELECT id FROM (`+fimEligible+`) t(id,name,agent)`)
	if err != nil {
		return err
	}
	following, err := m.texts(ctx, `SELECT environment_id::text FROM fim_hosts WHERE group_id IS NOT NULL`)
	if err != nil {
		return err
	}
	wanted := map[string]FIMConfig{}
	for _, id := range chosen {
		c, err := readFIMGroup(ctx, m.DB, id)
		if err != nil {
			return err
		}
		for _, env := range byID[id] {
			if _, taken := wanted[env]; !taken && slices.Contains(eligible, env) {
				wanted[env] = c
			}
		}
	}
	for _, env := range following {
		if _, ok := wanted[env]; !ok {
			if err := m.syncFIMServer(ctx, env, nil); err != nil {
				return err
			}
		}
	}
	for env, c := range wanted {
		if err := m.syncFIMServer(ctx, env, &c); err != nil {
			return err
		}
	}
	return nil
}

// syncFIMServer brings one Server in line with its group; nil when it has
// none any more.
func (m *Module) syncFIMServer(ctx context.Context, env string, want *FIMConfig) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	cur, err := readFIMLocked(ctx, tx, env)
	if err != nil {
		return err
	}
	switch {
	case cur.Version > 0 && cur.GroupID == "":
		// Its own choice wins.
		return nil
	case want == nil:
		if cur.GroupID == "" {
			return nil
		}
		err = forgetFIM(ctx, tx, env)
	case cur.sameChoice(*want) && cur.GroupID == want.GroupID:
		return nil
	default:
		next := *want
		next.EnvironmentID, next.Version = env, cur.Version+1
		err = writeFIM(ctx, tx, cur, next)
	}
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// sameChoice compares what was chosen, not who chose it and when.
func (c FIMConfig) sameChoice(o FIMConfig) bool {
	return c.Enabled == o.Enabled && slices.Equal(c.Paths, o.Paths) && slices.Equal(c.Exclude, o.Exclude) && c.Sensors == o.Sensors &&
		c.Diffs == o.Diffs && c.EveryMinutes == o.EveryMinutes && c.MaxFiles == o.MaxFiles && c.MaxMB == o.MaxMB && c.MaxFileMB == o.MaxFileMB &&
		c.CPUPercent == o.CPUPercent
}

// writeFIM saves a Server's choice. Changing what is watched, or turning it
// off, forgets the baseline; without differences no text is kept.
func writeFIM(ctx context.Context, tx pgx.Tx, before, in FIMConfig) error {
	var group any
	if in.GroupID != "" {
		group = in.GroupID
	}
	if _, err := tx.Exec(ctx, `INSERT INTO fim_hosts(environment_id,enabled,paths,exclude,sensors,every_minutes,max_files,max_mb,max_file_mb,cpu_percent,version,updated_at,updated_by,diffs,group_id)
 VALUES($1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15::uuid)
 ON CONFLICT(environment_id) DO UPDATE SET enabled=EXCLUDED.enabled,paths=EXCLUDED.paths,exclude=EXCLUDED.exclude,sensors=EXCLUDED.sensors,
 every_minutes=EXCLUDED.every_minutes,max_files=EXCLUDED.max_files,max_mb=EXCLUDED.max_mb,max_file_mb=EXCLUDED.max_file_mb,cpu_percent=EXCLUDED.cpu_percent,
 version=EXCLUDED.version,updated_at=EXCLUDED.updated_at,updated_by=EXCLUDED.updated_by,diffs=EXCLUDED.diffs,group_id=EXCLUDED.group_id`,
		in.EnvironmentID, in.Enabled, mustJSON(in.Paths), mustJSON(in.Exclude), in.Sensors, in.EveryMinutes, in.MaxFiles, in.MaxMB, in.MaxFileMB, in.CPUPercent,
		in.Version, in.UpdatedAt, in.UpdatedBy, in.Diffs, group); err != nil {
		return err
	}
	fresh := !slices.Equal(before.Paths, in.Paths) || !slices.Equal(before.Exclude, in.Exclude) || !in.Enabled
	if fresh {
		if _, err := tx.Exec(ctx, `DELETE FROM fim_baselines WHERE environment_id::text=$1`, in.EnvironmentID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE fim_hosts SET baseline_at=NULL,checked_at=NULL WHERE environment_id::text=$1`, in.EnvironmentID); err != nil {
			return err
		}
	}
	if fresh || !in.Diffs {
		if _, err := tx.Exec(ctx, `DELETE FROM fim_texts WHERE environment_id::text=$1`, in.EnvironmentID); err != nil {
			return err
		}
	}
	return nil
}

// texts runs a query that answers one column of text.
func (m *Module) texts(ctx context.Context, q string) ([]string, error) {
	rows, err := m.DB.Query(ctx, q)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// validText says whether the database can hold a text.
func validText(s string) bool { return utf8.ValidString(s) && !strings.ContainsRune(s, 0) }
