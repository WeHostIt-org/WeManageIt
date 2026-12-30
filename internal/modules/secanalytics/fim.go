package secanalytics

// File integrity monitoring (phase SA2). Each Server where it is turned on
// is scanned by its agent on a schedule (agentprotocol.FIMScanTask): the
// agent sends metadata and SHA-256 hashes of the files below the watched
// paths, never their contents (but see fimdiff.go), and with sensors the host's users, groups,
// kernel modules and containers with host access. Core keeps the last scan
// as the baseline (fim_baselines) and records what changed (fim_changes),
// which detection rules over the "fim" source turn into hits and alerts.
// Nothing here changes a Server.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
)

// FIMRight lets its holder choose what file integrity monitoring watches on
// the Servers they may change, and start a scan (administrators always
// may).
const FIMRight = "fim.collect"

// errAgentPredatesFIM is what the agents module answers for an old agent.
var errAgentPredatesFIM = "predates file integrity monitoring"

// fimMaxChanges is the most changes one scan records; more are counted.
const fimMaxChanges = 1000

// fimEligible are agent-managed Servers with host management on.
const fimEligible = `SELECT e.id::text,e.name,substr(e.endpoint,9) FROM environments e
 JOIN host_management h ON h.environment_id=e.id AND h.enabled
 WHERE e.endpoint LIKE 'agent://%'`

// FIMConfig is a Server's file integrity choices. Off until turned on.
type FIMConfig struct {
	EnvironmentID string   `json:"environmentId"`
	Enabled       bool     `json:"enabled"`
	Paths         []string `json:"paths"`
	Exclude       []string `json:"exclude"`
	Sensors       bool     `json:"sensors"`
	// Diffs keeps what changed inside the configuration files on the fixed
	// list, secrets masked; it holds only while the installation allows it.
	Diffs bool `json:"diffs"`
	// GroupID is the group this choice comes from; empty for a Server's own.
	GroupID string `json:"groupId,omitempty"`
	// EveryMinutes is how often the Server is scanned (15–1440).
	EveryMinutes int `json:"everyMinutes"`
	// Budgets of one scan, within the agent's hard caps.
	MaxFiles   int        `json:"maxFiles"`
	MaxMB      int        `json:"maxMB"`
	MaxFileMB  int        `json:"maxFileMB"`
	CPUPercent int        `json:"cpuPercent"`
	Version    int        `json:"version"`
	UpdatedAt  *time.Time `json:"updatedAt,omitempty"`
	UpdatedBy  string     `json:"updatedBy,omitempty"`
}

func defaultFIM(env string) FIMConfig {
	return FIMConfig{EnvironmentID: env, Paths: slices.Clone(agentprotocol.FIMDefaultPaths), Exclude: []string{"*.swp", "/etc/ld.so.cache"},
		Sensors: true, EveryMinutes: 60, MaxFiles: agentprotocol.FIMDefaultFiles, MaxMB: agentprotocol.FIMDefaultMB,
		MaxFileMB: agentprotocol.FIMDefaultFileMB, CPUPercent: agentprotocol.FIMDefaultCPUPercent}
}

func (c *FIMConfig) normalize() {
	clean := func(in []string) []string {
		out := []string{}
		for _, s := range in {
			if s = strings.TrimSpace(s); s != "" && !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
		return out
	}
	c.Paths, c.Exclude = clean(c.Paths), clean(c.Exclude)
}

func (c FIMConfig) validate() error {
	switch {
	case len(c.Paths) == 0 || len(c.Paths) > agentprotocol.FIMMaxPaths:
		return fmt.Errorf("Watch 1 to %d paths", agentprotocol.FIMMaxPaths)
	case len(c.Exclude) > agentprotocol.FIMMaxExcludes:
		return fmt.Errorf("At most %d exclusions", agentprotocol.FIMMaxExcludes)
	case c.EveryMinutes < 15 || c.EveryMinutes > 1440:
		return errors.New("Scan every 15 to 1,440 minutes")
	case c.MaxFiles < 100 || c.MaxFiles > agentprotocol.FIMMaxFiles:
		return fmt.Errorf("Files per scan are 100 to %d", agentprotocol.FIMMaxFiles)
	case c.MaxMB < 1 || c.MaxMB > agentprotocol.FIMMaxMB:
		return fmt.Errorf("Data hashed per scan is 1 to %d MB", agentprotocol.FIMMaxMB)
	case c.MaxFileMB < 1 || c.MaxFileMB > agentprotocol.FIMMaxFileMB:
		return fmt.Errorf("The largest file hashed is 1 to %d MB", agentprotocol.FIMMaxFileMB)
	case c.CPUPercent < 5 || c.CPUPercent > agentprotocol.FIMMaxCPUPercent:
		return fmt.Errorf("The processor share is 5 to %d %%", agentprotocol.FIMMaxCPUPercent)
	}
	for _, p := range c.Paths {
		if !agentprotocol.ValidFIMPath(p) {
			return fmt.Errorf("%s is not a path that can be watched: use %s or a path below them, in letters, digits and . _ - @ + /", p, strings.Join(agentprotocol.FIMAllowedRoots, ", "))
		}
	}
	for _, e := range c.Exclude {
		if !agentprotocol.ValidFIMExclude(e) {
			return fmt.Errorf("%s is not a valid exclusion: a pattern over a path (starting with /) or a file name, using * and ?", e)
		}
	}
	return nil
}

func (c FIMConfig) request() agentprotocol.FIMScanRequest {
	return agentprotocol.FIMScanRequest{Paths: c.Paths, Exclude: c.Exclude, MaxFiles: c.MaxFiles, MaxMB: c.MaxMB, MaxFileMB: c.MaxFileMB,
		CPUPercent: c.CPUPercent, Sensors: c.Sensors}
}

type querier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func readFIM(ctx context.Context, q querier, env string) (FIMConfig, error) {
	c := defaultFIM(env)
	var paths, exclude []byte
	err := q.QueryRow(ctx, `SELECT enabled,paths,exclude,sensors,every_minutes,max_files,max_mb,max_file_mb,cpu_percent,version,updated_at,updated_by,diffs,COALESCE(group_id::text,'')
 FROM fim_hosts WHERE environment_id::text=$1`, env).Scan(&c.Enabled, &paths, &exclude, &c.Sensors, &c.EveryMinutes, &c.MaxFiles, &c.MaxMB,
		&c.MaxFileMB, &c.CPUPercent, &c.Version, &c.UpdatedAt, &c.UpdatedBy, &c.Diffs, &c.GroupID)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	_ = json.Unmarshal(paths, &c.Paths)
	_ = json.Unmarshal(exclude, &c.Exclude)
	if c.Paths == nil {
		c.Paths = []string{}
	}
	if c.Exclude == nil {
		c.Exclude = []string{}
	}
	return c, nil
}

// FIMSettings are file integrity monitoring's installation-wide settings.
type FIMSettings struct {
	// Stopped is the kill switch: no Server is scanned while it is set.
	Stopped bool `json:"stopped"`
	// Concurrency is how many Servers are scanned at once (1–8).
	Concurrency int `json:"concurrency"`
	// Diffs allows keeping what changed inside configuration files, on the
	// Servers and groups that turn it on.
	Diffs   bool `json:"diffs"`
	Version int  `json:"version"`
}

func readFIMSettings(ctx context.Context, q querier) (FIMSettings, error) {
	s := FIMSettings{Concurrency: 2}
	var raw []byte
	err := q.QueryRow(ctx, `SELECT value FROM settings WHERE key='fim'`).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if json.Unmarshal(raw, &s) != nil || s.Concurrency < 1 || s.Concurrency > 8 {
		s.Concurrency = 2
	}
	return s, nil
}

// fimKinds name the agent's entry kinds.
var fimKinds = map[string]string{agentprotocol.FIMFile: "file", agentprotocol.FIMDir: "directory", agentprotocol.FIMLink: "link", agentprotocol.FIMOther: "other"}

// fimRow is one baseline entry.
type fimRow struct {
	Kind            string
	Size            int64
	Mode, UID, GID  int
	MTime, CTime    int64
	SHA, Target     string
	Skipped, Detail string
}

// FIMState is a file's or sensor item's state before or after a change.
type FIMState struct {
	Size    int64      `json:"size,omitempty"`
	Mode    string     `json:"mode,omitempty"`
	Owner   string     `json:"owner,omitempty"`
	MTime   *time.Time `json:"mtime,omitempty"`
	SHA256  string     `json:"sha256,omitempty"`
	Target  string     `json:"target,omitempty"`
	Skipped string     `json:"skipped,omitempty"`
	Detail  string     `json:"detail,omitempty"`
}

func (r fimRow) state() *FIMState {
	s := &FIMState{SHA256: r.SHA, Target: r.Target, Skipped: r.Skipped, Detail: r.Detail}
	if !sensorKind(r.Kind) {
		s.Size, s.Mode, s.Owner = r.Size, fmt.Sprintf("%04o", r.Mode), fmt.Sprintf("%d:%d", r.UID, r.GID)
		if r.MTime > 0 {
			t := time.Unix(r.MTime, 0).UTC()
			s.MTime = &t
		}
	}
	return s
}

func sensorKind(k string) bool {
	return k == agentprotocol.SensorUser || k == agentprotocol.SensorGroup || k == agentprotocol.SensorModule || k == agentprotocol.SensorContainer
}

// fimDiff says how an entry changed: modified (contents, target, kind or a
// sensor's detail; for a file without a hash its size or times), metadata
// (permissions or owner only) or "" when it did not.
func fimDiff(prev, cur fimRow) string {
	switch {
	case prev.Kind != cur.Kind, prev.Target != cur.Target, prev.Detail != cur.Detail:
		return "modified"
	case prev.SHA != "" && cur.SHA != "" && prev.SHA != cur.SHA:
		return "modified"
	case cur.Kind == "file" && (prev.SHA == "" || cur.SHA == "") && (prev.Size != cur.Size || prev.MTime != cur.MTime || prev.CTime != cur.CTime):
		return "modified"
	case prev.Mode != cur.Mode || prev.UID != cur.UID || prev.GID != cur.GID:
		return "metadata"
	}
	return ""
}

// fimCategory groups a path for rules and filters.
func fimCategory(p, kind string) string {
	switch kind {
	case agentprotocol.SensorUser, agentprotocol.SensorGroup:
		return "account"
	case agentprotocol.SensorModule:
		return "kernel_module"
	case agentprotocol.SensorContainer:
		return "container"
	}
	under := func(dirs ...string) bool {
		for _, d := range dirs {
			if p == d || strings.HasPrefix(p, d+"/") {
				return true
			}
		}
		return false
	}
	base := path.Base(p)
	switch {
	case strings.Contains(p, "/.ssh/") && strings.HasPrefix(base, "authorized_keys"):
		return "ssh_keys"
	case under("/etc/ssh", "/root/.ssh") || strings.Contains(p, "/.ssh/") || strings.HasSuffix(p, "/.ssh"):
		return "ssh"
	case under("/etc/crontab", "/etc/cron.d", "/etc/cron.daily", "/etc/cron.hourly", "/etc/cron.weekly", "/etc/cron.monthly", "/var/spool/cron", "/etc/anacrontab"):
		return "cron"
	case under("/etc/systemd", "/lib/systemd/system", "/usr/lib/systemd/system"):
		return "systemd"
	case under("/etc/sudoers", "/etc/sudoers.d"):
		return "sudo"
	case under("/etc/passwd", "/etc/group", "/etc/shadow", "/etc/gshadow"):
		return "account"
	case under("/etc/docker"):
		return "docker"
	case under("/bin", "/sbin", "/usr/bin", "/usr/sbin", "/usr/local/bin", "/usr/local/sbin"):
		return "binary"
	case under("/boot"):
		return "boot"
	case under("/lib/modules", "/usr/lib/modules"):
		return "kernel_module"
	case under("/opt", "/srv"):
		return "application"
	case under("/etc"):
		return "config"
	}
	return "other"
}

// fimHost is what Core keeps of a Server's last scan.
type fimHost struct {
	baselineAt *time.Time
	pkgDigest  string
	pkgAt      *time.Time
}

// fimResult is what applying a scan did.
type fimResult struct {
	Baseline bool `json:"baseline"`
	Changes  int  `json:"changes"`
	Dropped  int  `json:"dropped"`
}

// applyScan compares a scan with the Server's baseline, records the
// changes and makes the scan the new baseline. The first scan only takes
// the baseline. Removals are recorded only when the scan was complete.
func (m *Module) applyScan(ctx context.Context, env string, cfg FIMConfig, res agentprotocol.FIMScan) (fimResult, error) {
	var out fimResult
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.fim.scan:' || $1))`, env); err != nil {
		return out, err
	}
	var h fimHost
	err = tx.QueryRow(ctx, `SELECT baseline_at,pkg_digest,pkg_at FROM fim_hosts WHERE environment_id::text=$1`, env).Scan(&h.baselineAt, &h.pkgDigest, &h.pkgAt)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return out, err
	}
	prev := map[string]fimRow{}
	rows, err := tx.Query(ctx, `SELECT path,kind,size,mode,uid,gid,mtime,ctime,sha256,target,skipped,detail FROM fim_baselines WHERE environment_id::text=$1`, env)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var p string
		var r fimRow
		if err = rows.Scan(&p, &r.Kind, &r.Size, &r.Mode, &r.UID, &r.GID, &r.MTime, &r.CTime, &r.SHA, &r.Target, &r.Skipped, &r.Detail); err != nil {
			rows.Close()
			return out, err
		}
		prev[p] = r
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return out, err
	}
	cur := make(map[string]fimRow, len(res.Entries)+len(res.Sensors))
	for _, e := range res.Entries {
		cur[e.Path] = fimRow{Kind: fimKinds[e.Kind], Size: e.Size, Mode: int(e.Mode), UID: e.UID, GID: e.GID, MTime: e.MTime, CTime: e.CTime,
			SHA: e.SHA256, Target: e.Target, Skipped: e.Skipped}
	}
	for _, s := range res.Sensors {
		cur[s.Kind+":"+s.Name] = fimRow{Kind: s.Kind, Detail: s.Detail}
	}
	now := m.now().UTC()
	first := h.baselineAt == nil
	pkgChanged := h.pkgDigest != "" && res.PackageDigest != "" && h.pkgDigest != res.PackageDigest
	during := func(r fimRow) bool {
		if !pkgChanged {
			return false
		}
		switch r.Kind {
		case agentprotocol.SensorModule, agentprotocol.SensorContainer:
			return false
		case agentprotocol.SensorUser, agentprotocol.SensorGroup:
			return true
		}
		// A file changed by the package manager changed near the time its
		// database did: within half an hour (its inode change time, which
		// no program can set back).
		if r.CTime == 0 || res.PackageChangedAt.IsZero() {
			return true
		}
		d := res.PackageChangedAt.Unix() - r.CTime
		return d >= -1800 && d <= 1800
	}
	type change struct {
		path, kind, change string
		during             bool
		before, after      *FIMState
	}
	var changes []change
	var upsert []string
	for p, r := range cur {
		old, ok := prev[p]
		if ok && old == r {
			continue
		}
		upsert = append(upsert, p)
		if first {
			continue
		}
		if !ok {
			changes = append(changes, change{p, r.Kind, "added", during(r), nil, r.state()})
		} else if d := fimDiff(old, r); d != "" {
			changes = append(changes, change{p, r.Kind, d, during(r), old.state(), r.state()})
		}
	}
	var removed []string
	for p, old := range prev {
		if _, ok := cur[p]; ok {
			continue
		}
		sensor := sensorKind(old.Kind)
		switch {
		case sensor && !cfg.Sensors:
			// Sensors were turned off: forget them quietly.
			removed = append(removed, p)
		case sensor && len(res.Sensors) > 0, !sensor && res.Complete:
			removed = append(removed, p)
			if !first {
				changes = append(changes, change{p, old.Kind, "removed", during(old), old.state(), nil})
			}
		}
	}
	slices.SortFunc(changes, func(a, b change) int { return strings.Compare(a.path, b.path) })
	if len(changes) > fimMaxChanges {
		out.Dropped = len(changes) - fimMaxChanges
		changes = changes[:fimMaxChanges]
	}
	hashes := map[string][2]string{}
	for _, c := range changes {
		var h [2]string
		if c.before != nil {
			h[0] = c.before.SHA256
		}
		if c.after != nil {
			h[1] = c.after.SHA256
		}
		if c.kind == "file" && c.change != "metadata" {
			hashes[c.path] = h
		}
	}
	diffs, err := m.applyTexts(ctx, tx, env, first, hashes, res)
	if err != nil {
		return out, err
	}
	if len(changes) > 0 {
		var ps, ks, cs, cats, bs, as, fs []string
		var ds []bool
		for _, c := range changes {
			ps, ks, cs, cats, ds = append(ps, c.path), append(ks, c.kind), append(cs, c.change), append(cats, fimCategory(c.path, c.kind)), append(ds, c.during)
			bs, as, fs = append(bs, jsonOrEmpty(c.before)), append(as, jsonOrEmpty(c.after)), append(fs, diffs[c.path])
		}
		if _, err = tx.Exec(ctx, `INSERT INTO fim_changes(environment_id,path,kind,change,category,during_update,before,after,detected_at,diff)
 SELECT $1::uuid,p,k,c,cat,d,NULLIF(b,'')::jsonb,NULLIF(a,'')::jsonb,$2,NULLIF(f,'')::jsonb FROM unnest($3::text[],$4::text[],$5::text[],$6::text[],$7::bool[],$8::text[],$9::text[],$10::text[]) AS x(p,k,c,cat,d,b,a,f)`,
			env, now, ps, ks, cs, cats, ds, bs, as, fs); err != nil {
			return out, err
		}
	}
	slices.Sort(upsert)
	for i := 0; i < len(upsert); i += 20000 {
		part := upsert[i:min(i+20000, len(upsert))]
		var kinds, shas, targets, skipped, details []string
		var sizes, mtimes, ctimes []int64
		var modes, uids, gids []int32
		for _, p := range part {
			r := cur[p]
			kinds, shas, targets, skipped, details = append(kinds, r.Kind), append(shas, r.SHA), append(targets, r.Target), append(skipped, r.Skipped), append(details, r.Detail)
			sizes, mtimes, ctimes = append(sizes, r.Size), append(mtimes, r.MTime), append(ctimes, r.CTime)
			modes, uids, gids = append(modes, int32(r.Mode)), append(uids, int32(r.UID)), append(gids, int32(r.GID))
		}
		if _, err = tx.Exec(ctx, `INSERT INTO fim_baselines(environment_id,path,kind,size,mode,uid,gid,mtime,ctime,sha256,target,skipped,detail,seen_at)
 SELECT $1::uuid,p,k,s,mo,u,g,mt,ct,h,t,z,d,$2 FROM unnest($3::text[],$4::text[],$5::bigint[],$6::int[],$7::int[],$8::int[],$9::bigint[],$10::bigint[],$11::text[],$12::text[],$13::text[],$14::text[])
 AS x(p,k,s,mo,u,g,mt,ct,h,t,z,d)
 ON CONFLICT(environment_id,path) DO UPDATE SET kind=EXCLUDED.kind,size=EXCLUDED.size,mode=EXCLUDED.mode,uid=EXCLUDED.uid,gid=EXCLUDED.gid,
 mtime=EXCLUDED.mtime,ctime=EXCLUDED.ctime,sha256=EXCLUDED.sha256,target=EXCLUDED.target,skipped=EXCLUDED.skipped,detail=EXCLUDED.detail,seen_at=EXCLUDED.seen_at`,
			env, now, part, kinds, sizes, modes, uids, gids, mtimes, ctimes, shas, targets, skipped, details); err != nil {
			return out, err
		}
	}
	if len(removed) > 0 {
		if _, err = tx.Exec(ctx, `DELETE FROM fim_baselines WHERE environment_id::text=$1 AND path = ANY($2)`, env, removed); err != nil {
			return out, err
		}
	}
	refused, _ := json.Marshal(res.Refused)
	baselineAt := h.baselineAt
	if first {
		baselineAt = &now
	}
	var pkgAt any
	if !res.PackageChangedAt.IsZero() {
		pkgAt = res.PackageChangedAt
	}
	if _, err = tx.Exec(ctx, `INSERT INTO fim_hosts(environment_id) VALUES($1::uuid) ON CONFLICT DO NOTHING`, env); err != nil {
		return out, err
	}
	if _, err = tx.Exec(ctx, `UPDATE fim_hosts SET state='ok',message='',checked_at=$2,took_ms=$3,files=$4,hashed_bytes=$5,complete=$6,stopped=$7,refused=$8,
 baseline_at=$9,dropped=$10,pkg_digest=$11,pkg_at=$12 WHERE environment_id::text=$1`,
		env, now, res.TookMillis, len(res.Entries), res.HashedBytes, res.Complete, res.Stopped, refused, baselineAt, out.Dropped, res.PackageDigest, pkgAt); err != nil {
		return out, err
	}
	out.Baseline, out.Changes = first, len(changes)
	return out, tx.Commit(ctx)
}

func jsonOrEmpty(s *FIMState) string {
	if s == nil {
		return ""
	}
	b, _ := json.Marshal(s)
	return string(b)
}

// noteFIM records a scan that did not come back.
func (m *Module) noteFIM(ctx context.Context, env, state, message string) {
	_, _ = m.DB.Exec(ctx, `UPDATE fim_hosts SET state=$2,message=$3,checked_at=$4 WHERE environment_id::text=$1`, env, state, message, m.now().UTC())
}

// scanOne scans one Server and applies the result.
func (m *Module) scanOne(ctx context.Context, env, agent string) (fimResult, error) {
	if _, busy := m.scanning.LoadOrStore(env, true); busy {
		return fimResult{}, errors.New("A scan of this Server is under way")
	}
	defer m.scanning.Delete(env)
	cfg, err := readFIM(ctx, m.DB, env)
	if err != nil {
		return fimResult{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, (agentprotocol.FIMMaxSeconds+60)*time.Second)
	defer cancel()
	req := cfg.request()
	if req.Texts, err = diffsOn(ctx, m.DB, env); err != nil {
		return fimResult{}, err
	}
	res, err := m.FIMScan(ctx, agent, req)
	switch {
	case err != nil && strings.Contains(err.Error(), errAgentPredatesFIM):
		m.noteFIM(ctx, env, "old_agent", err.Error())
		return fimResult{}, err
	case err != nil:
		m.noteFIM(ctx, env, "error", err.Error())
		return fimResult{}, err
	case res.State != agentprotocol.FirewallOK:
		m.noteFIM(ctx, env, res.State, res.Message)
		return fimResult{}, errors.New(res.Message)
	}
	out, err := m.applyScan(ctx, env, cfg, res)
	if err != nil {
		m.noteFIM(ctx, env, "error", "Recording the scan failed")
	}
	return out, err
}

// scanDue starts scans of the Servers that are due, a few at a time,
// unless the kill switch is on.
func (m *Module) scanDue(ctx context.Context) {
	s, err := readFIMSettings(ctx, m.DB)
	if err != nil || s.Stopped {
		return
	}
	busy := 0
	m.scanning.Range(func(any, any) bool { busy++; return true })
	if busy >= s.Concurrency {
		return
	}
	now := m.now().UTC()
	rows, err := m.DB.Query(ctx, `SELECT t.id,t.agent FROM (`+fimEligible+`) t(id,name,agent) JOIN fim_hosts h ON h.environment_id::text=t.id
 WHERE h.enabled AND (h.checked_at IS NULL OR h.checked_at < $1::timestamptz - make_interval(mins => h.every_minutes))
 ORDER BY h.checked_at NULLS FIRST LIMIT $2`, now, s.Concurrency-busy)
	if err != nil {
		return
	}
	type due struct{ env, agent string }
	var list []due
	for rows.Next() {
		var d due
		if rows.Scan(&d.env, &d.agent) == nil {
			list = append(list, d)
		}
	}
	rows.Close()
	for _, d := range list {
		// Claim it, so it is not picked again while it runs.
		if _, err := m.DB.Exec(ctx, `UPDATE fim_hosts SET checked_at=$2 WHERE environment_id::text=$1`, d.env, now); err != nil {
			continue
		}
		go func(d due) {
			if _, err := m.scanOne(context.WithoutCancel(ctx), d.env, d.agent); err != nil && ctx.Err() == nil {
				slog.InfoContext(ctx, "File integrity: a scan did not finish", "server_id", d.env, "error", err)
			}
		}(d)
	}
}

// fetchFIM reads file integrity changes for rules.
func (m *Module) fetchFIM(ctx context.Context, q read) (fetched, error) {
	args := []any{q.Envs, nullTime(q.From), nullTime(q.To), q.AfterID}
	where := pushSQL("c", q.Push, &args)
	args = append(args, q.Limit+1)
	order := "c.id"
	if q.AfterID == 0 {
		order = "c.detected_at, c.id"
	}
	rows, err := m.DB.Query(ctx, `SELECT c.id,c.detected_at,c.path,c.kind,c.change,c.category,c.during_update,COALESCE(c.before,'null'),COALESCE(c.after,'null'),
 c.environment_id::text,e.name FROM fim_changes c JOIN environments e ON e.id=c.environment_id
 WHERE c.environment_id::text = ANY($1) AND ($2::timestamptz IS NULL OR c.detected_at >= $2) AND ($3::timestamptz IS NULL OR c.detected_at < $3)
 AND ($4=0 OR c.id > $4)`+where+` ORDER BY `+order+` LIMIT $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		return fetched{}, err
	}
	defer rows.Close()
	var out fetched
	for rows.Next() {
		var id int64
		var at time.Time
		var p, kind, chg, cat, env, server string
		var during bool
		var before, after []byte
		if err := rows.Scan(&id, &at, &p, &kind, &chg, &cat, &during, &before, &after, &env, &server); err != nil {
			return out, err
		}
		if len(out.recs) == q.Limit {
			out.more = true
			break
		}
		var b, a FIMState
		_ = json.Unmarshal(before, &b)
		_ = json.Unmarshal(after, &a)
		f := map[string]any{"path": p, "kind": kind, "change": chg, "category": cat, "duringUpdate": map[bool]string{true: "yes", false: "no"}[during],
			"environment": env, "server": server}
		now := a
		if chg == "removed" {
			now = b
		}
		set(f, "mode", now.Mode)
		set(f, "owner", now.Owner)
		set(f, "detail", now.Detail)
		set(f, "hashBefore", b.SHA256)
		set(f, "hashAfter", a.SHA256)
		out.recs = append(out.recs, &Record{Key: "c" + strconv.FormatInt(id, 10), At: at, Env: env, Server: server, Weight: 1, F: f})
		if id > out.maxID {
			out.maxID = id
		}
		if at.After(out.last) {
			out.last = at
		}
	}
	return out, rows.Err()
}
