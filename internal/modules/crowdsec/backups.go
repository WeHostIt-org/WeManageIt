package crowdsec

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/crowdsecconf"
	"wemanageit/internal/fwrules"
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// CrowdSec backups: the managed configuration files, the installed hub
// items, the lists (decisions, allowlists, bouncer and machine names) and
// the Local API's SQLite database, taken on a schedule, on demand and
// before every plan is applied. Each is sealed in Core's vault at once,
// bound to its own ID, its Server and its tenant, so it opens nowhere
// else. Its contents are never shown, logged or returned: restores are
// reviewed plans that show masked diffs of the viewable files and only
// the names of credentials files.

const backupPurpose = "crowdsec.backup"

// backupArchive is what a backup seals.
type backupArchive struct {
	Version      int                                `json:"version"`
	Engine       string                             `json:"engine"`
	Files        []agentprotocol.CrowdSecBackupFile `json:"files"`
	Hub          []string                           `json:"hub"`
	Lists        map[string][]byte                  `json:"lists,omitempty"`
	Database     []byte                             `json:"database,omitempty"`
	DatabaseWAL  []byte                             `json:"databaseWal,omitempty"`
	DatabaseNote string                             `json:"databaseNote,omitempty"`
	digest       string
}

// ManifestEntry is a file in a backup, without its content.
type ManifestEntry struct {
	Path      string `json:"path"`
	Class     string `json:"class"`
	Size      int    `json:"size"`
	Sensitive bool   `json:"sensitive,omitempty"`
}

// Backup is a backup's description; its contents stay sealed.
type Backup struct {
	ID        string          `json:"id"`
	Reason    string          `json:"reason"`
	Files     int             `json:"files"`
	Size      int64           `json:"size"`
	Includes  map[string]any  `json:"includes"`
	Manifest  []ManifestEntry `json:"manifest"`
	Note      string          `json:"note"`
	CreatedBy string          `json:"createdBy"`
	CreatedAt time.Time       `json:"createdAt"`
	// Engine is where CrowdSec ran: host, or its container (by ID).
	Engine string `json:"engine"`
	// External is its copy in a Backup Repository: "copied", "only" (the
	// local copy was pruned), "failed" (ExternalError says why), "missing"
	// (the copy is gone from the repository) or "".
	External      string `json:"external,omitempty"`
	ExternalError string `json:"externalError,omitempty"`
}

// backupBinding binds a sealed backup to its ID, Server, tenant and the
// CrowdSec it was taken from (host, or the container by ID).
func backupBinding(id, env, tenantID, engine string) string {
	return id + "|" + env + "|" + tenantID + "|" + engine
}

// writeArchive writes a backup's archive as gzip-compressed JSON straight
// into w: the database goes through a base64 encoder into the compressor,
// never into one more whole copy in memory.
func writeArchive(w io.Writer, a *backupArchive) error {
	zw := gzip.NewWriter(w)
	put := func(s string) error { _, err := io.WriteString(zw, s); return err }
	field := func(name string, v any) error {
		b, err := json.Marshal(v)
		if err == nil {
			err = put(`"` + name + `":`)
		}
		if err == nil {
			_, err = zw.Write(b)
		}
		if err == nil {
			err = put(",")
		}
		return err
	}
	bytesField := func(name string, b []byte) error {
		if b == nil {
			return nil
		}
		if err := put(`"` + name + `":"`); err != nil {
			return err
		}
		enc := base64.NewEncoder(base64.StdEncoding, zw)
		if _, err := enc.Write(b); err != nil {
			return err
		}
		if err := enc.Close(); err != nil {
			return err
		}
		return put(`",`)
	}
	err := put("{")
	for _, f := range []func() error{
		func() error { return field("version", a.Version) },
		func() error { return field("engine", a.Engine) },
		func() error { return field("files", a.Files) },
		func() error { return field("hub", a.Hub) },
		func() error { return field("lists", a.Lists) },
		func() error { return bytesField("database", a.Database) },
		func() error { return bytesField("databaseWal", a.DatabaseWAL) },
	} {
		if err == nil {
			err = f()
		}
	}
	if err == nil {
		b, _ := json.Marshal(a.DatabaseNote)
		err = put(`"databaseNote":` + string(b) + "}")
	}
	if cerr := zw.Close(); err == nil {
		err = cerr
	}
	return err
}

// takeBackup reads a backup through the agent and seals it at once. The
// Server's backup state records the attempt, so scheduled backups take
// the Servers longest without one first and failures are counted.
func (m *Module) takeBackup(ctx context.Context, env, server, agent, reason, actor, note string) (Backup, error) {
	if m.Backup == nil || m.Vault == nil {
		return Backup{}, errors.New("This edition does not back up CrowdSec")
	}
	s, err := m.Settings(ctx)
	if err != nil {
		return Backup{}, err
	}
	_, _ = m.DB.Exec(ctx, `UPDATE crowdsec_servers SET backup_attempt_at=$2 WHERE environment_id::text=$1`, env, m.now())
	b, err := m.sealBackup(ctx, env, server, agent, reason, actor, note, s)
	if err != nil {
		_, _ = m.DB.Exec(ctx, `UPDATE crowdsec_servers SET backup_failures=backup_failures+1,backup_error=$2 WHERE environment_id::text=$1`, env, clip(err.Error(), 300))
		return b, err
	}
	_, _ = m.DB.Exec(ctx, `UPDATE crowdsec_servers SET backup_failures=0,backup_error='',backup_old_agent=false WHERE environment_id::text=$1`, env)
	return b, nil
}

func (m *Module) sealBackup(ctx context.Context, env, server, agent, reason, actor, note string, s Settings) (Backup, error) {
	res, err := m.Backup(ctx, agent, agentprotocol.CrowdSecBackupRequest{Database: s.BackupDatabase, Lists: s.BackupLists})
	if err != nil {
		return Backup{}, err
	}
	if !res.OK {
		return Backup{}, errors.New(firstNonEmpty(res.Message, "CrowdSec could not be backed up"))
	}
	a := backupArchive{Version: 2, Engine: res.Engine, Hub: res.Hub, Lists: res.Lists, Database: res.Database, DatabaseWAL: res.DatabaseWAL, DatabaseNote: res.DatabaseNote}
	manifest := []ManifestEntry{}
	for _, f := range res.Files {
		class, ok := crowdsecconf.Class(f.Path)
		if !ok {
			continue
		}
		a.Files = append(a.Files, f)
		manifest = append(manifest, ManifestEntry{Path: f.Path, Class: class, Size: len(f.Data), Sensitive: crowdsecconf.Sensitive(class)})
	}
	// The agent's answer is not kept alongside the archive.
	res = agentprotocol.CrowdSecBackup{}
	lists := []string{}
	for k := range a.Lists {
		lists = append(lists, k)
	}
	sort.Strings(lists)
	var zipped bytes.Buffer
	if err := writeArchive(&zipped, &a); err != nil {
		return Backup{}, err
	}
	hasDB := a.Database != nil
	a.Database, a.DatabaseWAL = nil, nil
	b := Backup{ID: platform.ID(), Reason: reason, Files: len(manifest), Size: int64(zipped.Len()), Manifest: manifest, Note: clip(note, 200), CreatedBy: actor, CreatedAt: m.now(), Engine: a.Engine,
		Includes: map[string]any{"database": hasDB, "databaseNote": a.DatabaseNote, "lists": lists, "hub": len(a.Hub)}}
	tid := tenant.Of(ctx).String()
	digest := crowdsecconf.Sum(zipped.Bytes())
	sealed := m.Vault.SealBytesFor(backupPurpose, backupBinding(b.ID, env, tid, a.Engine), zipped.Bytes())
	zipped = bytes.Buffer{}
	rawIncludes, _ := json.Marshal(b.Includes)
	rawManifest, _ := json.Marshal(manifest)
	if _, err = m.DB.Exec(ctx, `INSERT INTO crowdsec_backups(id,environment_id,reason,files,size,includes,manifest,sealed,sealed_tenant,digest,engine,note,created_by,created_at)
 VALUES($1,$2::uuid,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`, b.ID, env, reason, b.Files, b.Size, rawIncludes, rawManifest, sealed, tid, digest, a.Engine, b.Note, actor, b.CreatedAt); err != nil {
		return Backup{}, err
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: actor, Action: "crowdsec.backup", Resource: b.ID, Outcome: "success", Category: "execution",
		Details: map[string]any{"server": env, "serverName": server, "reason": reason, "files": b.Files, "database": hasDB}})
	if reason != "before-change" && s.BackupRepository != "" {
		m.copyExternal(ctx, s.BackupRepository, externalCopy{Version: 1, ID: b.ID, Environment: env, Tenant: tid, Engine: a.Engine, Digest: digest, Reason: reason, CreatedAt: b.CreatedAt, Manifest: manifest, Sealed: sealed})
		_ = m.DB.QueryRow(ctx, `SELECT CASE WHEN external_key<>'' THEN 'copied' WHEN external_error<>'' THEN 'failed' ELSE '' END,external_error FROM crowdsec_backups WHERE id::text=$1`, b.ID).Scan(&b.External, &b.ExternalError)
	}
	m.pruneBackups(ctx, env, s.BackupKeep, s.BeforeChangeKeep, s.ExternalKeep)
	return b, nil
}

// openBackup opens a backup of a Server, only for the Server, tenant and
// CrowdSec it was sealed for.
func (m *Module) openBackup(ctx context.Context, env, id string) (backupArchive, error) {
	var a backupArchive
	var sealed, tid, digest, engine, repo, key string
	err := m.DB.QueryRow(ctx, `SELECT sealed,sealed_tenant,digest,engine,external_repository,external_key FROM crowdsec_backups WHERE id::text=$1 AND environment_id::text=$2`, id, env).Scan(&sealed, &tid, &digest, &engine, &repo, &key)
	if errors.Is(err, pgx.ErrNoRows) {
		return a, refuse(404, "No such backup for this Server")
	}
	if err != nil {
		return a, err
	}
	if owner, ok := m.serverTenantString(ctx, env); !ok || owner != tid {
		return a, refuse(409, "This backup cannot be opened for this Server")
	}
	if sealed == "" {
		if sealed, err = m.fetchExternal(ctx, env, id, repo, key, tid, digest, engine); err != nil {
			return a, err
		}
	}
	zipped, err := m.Vault.OpenBytesFor(backupPurpose, backupBinding(id, env, tid, engine), sealed)
	if err != nil {
		return a, refuse(409, "This backup cannot be opened for this Server")
	}
	if crowdsecconf.Sum(zipped) != digest {
		return a, refuse(409, "This backup is damaged")
	}
	zr, err := gzip.NewReader(bytes.NewReader(zipped))
	if err != nil {
		return a, refuse(409, "This backup is damaged")
	}
	if err := json.NewDecoder(io.LimitReader(zr, 256<<20)).Decode(&a); err != nil || a.Engine != engine {
		return a, refuse(409, "This backup is damaged")
	}
	a.digest = digest
	return a, nil
}

// restoreFiles are the managed files a restore writes; skipSensitive
// leaves out credentials and the main configuration (a backup of another
// CrowdSec).
func restoreFiles(a backupArchive, skipSensitive bool) []agentprotocol.CrowdSecFileChange {
	var out []agentprotocol.CrowdSecFileChange
	for _, f := range a.Files {
		if class, ok := crowdsecconf.Class(f.Path); ok && !(skipSensitive && crowdsecconf.Sensitive(class)) {
			out = append(out, agentprotocol.CrowdSecFileChange{Path: f.Path, Content: f.Data})
		}
	}
	return out
}

var uuidLike = regexp.MustCompile(`^[0-9a-fA-F-]{36}$`)

// restorePlan works out a restore: which files differ from the backup,
// with masked diffs of the viewable ones and only the names of credentials
// and the main configuration.
func (m *Module) restorePlan(ctx context.Context, r *http.Request, env, agent string, in PlanInput) (Plan, planBody, error) {
	var p Plan
	if !uuidLike.MatchString(in.BackupID) {
		return p, planBody{}, refuse(400, "Choose a backup")
	}
	var tid string
	if err := m.DB.QueryRow(ctx, `SELECT sealed_tenant FROM crowdsec_backups WHERE id::text=$1 AND environment_id::text=$2`, in.BackupID, env).Scan(&tid); err != nil {
		return p, planBody{}, refuse(404, "No such backup for this Server")
	}
	if tid != tenant.Of(r.Context()).String() {
		return p, planBody{}, refuse(404, "No such backup for this Server")
	}
	a, err := m.openBackup(ctx, env, in.BackupID)
	if err != nil {
		return p, planBody{}, err
	}
	if in.Database && a.Database == nil {
		return p, planBody{}, refuse(400, "This backup holds no Local API database")
	}
	cfg, err := m.readConfig(ctx, env, agent, nil)
	if err != nil {
		return p, planBody{}, err
	}
	// Credentials and the database belong to the CrowdSec they were taken
	// from: a backup of another container, or of the host, does not
	// restore them.
	other := a.Engine != cfg.Engine
	if other && in.Database {
		return p, planBody{}, refuse(409, "This backup was taken from another CrowdSec (another container, or the host): its Local API database is not restored here")
	}
	current := map[string]string{}
	for _, f := range cfg.Files {
		current[f.Path] = f.Content
	}
	p.Items, p.Files, p.Effects, p.Warnings, p.Tainted = []PlanItem{}, []PlanFile{}, []string{}, []string{}, []string{}
	inBackup := map[string]bool{}
	sensitive := 0
	for _, f := range a.Files {
		class, ok := crowdsecconf.Class(f.Path)
		if !ok {
			continue
		}
		inBackup[f.Path] = true
		sum, exists := cfg.FileHashes[f.Path]
		if exists && sum == crowdsecconf.Sum(f.Data) {
			continue
		}
		if other && crowdsecconf.Sensitive(class) {
			inBackup[f.Path] = false
			continue
		}
		pf := PlanFile{Path: f.Path, Change: "change", Sensitive: crowdsecconf.Sensitive(class)}
		if !exists {
			pf.Change = "add"
		}
		if pf.Sensitive {
			sensitive++
		} else if masked, _, err := crowdsecconf.MaskFile(class, f.Data); err == nil {
			pf.Diff = fwrules.Diff(current[f.Path], masked)
		}
		p.Files = append(p.Files, pf)
	}
	kept := []string{}
	for path := range cfg.FileHashes {
		if !inBackup[path] {
			kept = append(kept, path)
		}
	}
	sort.Strings(kept)
	for _, path := range kept {
		class, _ := crowdsecconf.Class(path)
		p.Files = append(p.Files, PlanFile{Path: path, Change: "keep", Sensitive: crowdsecconf.Sensitive(class)})
	}
	changed := len(p.Files) - len(kept)
	if changed == 0 && !in.Database {
		return p, planBody{}, refuse(400, "CrowdSec's configuration matches this backup; there is nothing to restore")
	}
	if changed > 0 {
		p.Effects = append(p.Effects, "Puts back "+plural(changed, "file")+" from the backup")
	}
	if len(kept) > 0 {
		p.Effects = append(p.Effects, "Keeps files that are not in the backup")
	}
	if sensitive > 0 {
		p.Warnings = append(p.Warnings, "Credentials or the main configuration change: CrowdSec signs in with what the backup holds. Their contents are never shown")
	}
	if other {
		p.Warnings = append(p.Warnings, "This backup was taken from another CrowdSec (another container, or the host): credentials and the main configuration are kept as they are")
	}
	if missing := missingHub(a.Hub, cfg.Catalog); len(missing) > 0 {
		p.Warnings = append(p.Warnings, "Hub items the backup had are not installed now; install them with a hub plan: "+strings.Join(missing, ", "))
	}
	if len(a.Lists) > 0 {
		p.Effects = append(p.Effects, "Decisions, allowlists and registrations in the backup are kept for reference and not restored")
	}
	p.Reload = "reload"
	body := planBody{BackupID: in.BackupID, Digest: a.digest, Database: in.Database, SkipSensitive: other}
	p.Returning = []string{}
	if in.Database && bytes.HasPrefix(a.Database, []byte("PGDMP")) {
		target := ""
		for _, f := range a.Files {
			if f.Path == "config.yaml" {
				target, _ = crowdsecconf.PostgresTarget(f.Data)
			}
		}
		if target == "" {
			return p, planBody{}, refuse(409, "This backup's PostgreSQL dump has no configuration naming the database it came from, so it is not restored")
		}
		body.DatabaseTarget, body.AllowSuperuser = target, in.AllowSuperuser
		p.DatabaseTarget, p.AllowSuperuser = target, in.AllowSuperuser
		p.Effects = append(p.Effects, "Restores the PostgreSQL database "+target+", the one the backup was taken from; the restore is refused if config.yaml points elsewhere when it runs")
		if in.AllowSuperuser {
			p.Warnings = append(p.Warnings, "Confirmed: the restore runs even when CrowdSec's database role is a PostgreSQL superuser, which lets the dump change anything in that server")
		} else {
			p.Effects = append(p.Effects, "The restore is refused if CrowdSec's database role is a PostgreSQL superuser, or that cannot be checked")
		}
	}
	if in.Database {
		p.Database, p.Reload = true, "restart"
		p.Warnings = append(p.Warnings, "CrowdSec stops while its Local API database is replaced: decisions, alerts and registrations made since the backup are lost")
		bouncers, machines, known := m.returning(ctx, env, a)
		for _, n := range bouncers {
			p.Returning = append(p.Returning, "bouncer "+n)
		}
		for _, n := range machines {
			p.Returning = append(p.Returning, "machine "+n)
		}
		switch {
		case !known:
			p.Warnings = append(p.Warnings, "Bouncers and machines removed since the backup come back with their old keys, and this backup has no list of them: check Bouncers and Machines after the restore")
		case len(p.Returning) > 0 && in.RemoveReturning:
			p.RemoveReturning = true
			body.DeleteBouncers, body.DeleteMachines = bouncers, machines
			p.Effects = append(p.Effects, "Removes again, right after the restore, the bouncers and machines removed since the backup: "+strings.Join(p.Returning, ", "))
		case len(p.Returning) > 0:
			p.Warnings = append(p.Warnings, "These were removed since the backup and come back with their old keys: "+strings.Join(p.Returning, ", ")+". Make the plan again with Remove Them Again to remove them in the same change")
		}
	}
	p.StateHash, p.Engine, p.BackupID, p.Label = cfg.StateHash, cfg.Engine, in.BackupID, "Restore the backup of "+m.backupTime(ctx, in.BackupID)
	return p, body, nil
}

// returning lists the bouncers and machines a backup's database has that
// the Local API no longer has (removed since): a restore brings them back
// with their old keys. known is false when the backup holds no lists.
func (m *Module) returning(ctx context.Context, env string, a backupArchive) (bouncers, machines []string, known bool) {
	var bl []agentprotocol.CrowdSecBouncer
	var ml []agentprotocol.CrowdSecMachine
	rb, okb := a.Lists["bouncers"]
	rm, okm := a.Lists["machines"]
	if (!okb && !okm) || (okb && json.Unmarshal(rb, &bl) != nil) || (okm && json.Unmarshal(rm, &ml) != nil) {
		return nil, nil, false
	}
	now := map[string]bool{}
	if rows, err := m.DB.Query(ctx, `SELECT 'b:'||name FROM crowdsec_bouncers WHERE environment_id::text=$1 UNION ALL SELECT 'm:'||machine_id FROM crowdsec_machines WHERE environment_id::text=$1`, env); err == nil {
		for rows.Next() {
			var k string
			if rows.Scan(&k) == nil {
				now[k] = true
			}
		}
		rows.Close()
	}
	for _, b := range bl {
		if objectName.MatchString(b.Name) && !now["b:"+b.Name] && len(bouncers) < 200 {
			bouncers = append(bouncers, b.Name)
		}
	}
	for _, x := range ml {
		if objectName.MatchString(x.MachineID) && !now["m:"+x.MachineID] && len(machines) < 200 {
			machines = append(machines, x.MachineID)
		}
	}
	sort.Strings(bouncers)
	sort.Strings(machines)
	return bouncers, machines, true
}

func (m *Module) backupTime(ctx context.Context, id string) string {
	var at time.Time
	if m.DB.QueryRow(ctx, `SELECT created_at FROM crowdsec_backups WHERE id::text=$1`, id).Scan(&at) != nil {
		return "a backup"
	}
	return at.UTC().Format("2006-01-02 15:04 UTC")
}

// missingHub lists hub items a backup had that are not installed now.
func missingHub(hub []string, catalog []agentprotocol.CrowdSecHubEntry) []string {
	now := map[string]bool{}
	for _, x := range catalog {
		if x.Installed {
			now[x.Kind+":"+x.Name] = true
		}
	}
	var out []string
	for _, h := range hub {
		if !now[h] {
			_, name, _ := strings.Cut(h, ":")
			out = append(out, name)
		}
		if len(out) >= 20 {
			out = append(out, "and more")
			break
		}
	}
	return out
}

func (m *Module) listBackups(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id::text,reason,files,size,includes,manifest,note,created_by,created_at,
 CASE WHEN external_missing THEN 'missing' WHEN external_key<>'' AND sealed='' THEN 'only' WHEN external_key<>'' THEN 'copied' WHEN external_error<>'' THEN 'failed' ELSE '' END,external_error FROM crowdsec_backups
 WHERE environment_id::text=$1 AND sealed_tenant=$2 ORDER BY created_at DESC LIMIT 200`, r.PathValue("id"), tenant.Of(r.Context()).String())
	if err != nil {
		platform.Error(w, 500, "Could not read the backups")
		return
	}
	defer rows.Close()
	out := []Backup{}
	for rows.Next() {
		var b Backup
		var inc, man []byte
		if rows.Scan(&b.ID, &b.Reason, &b.Files, &b.Size, &inc, &man, &b.Note, &b.CreatedBy, &b.CreatedAt, &b.External, &b.ExternalError) != nil {
			continue
		}
		_ = json.Unmarshal(inc, &b.Includes)
		_ = json.Unmarshal(man, &b.Manifest)
		out = append(out, b)
	}
	platform.JSON(w, 200, out)
}

// createBackup backs a Server's CrowdSec up now (administrators).
func (m *Module) createBackup(w http.ResponseWriter, r *http.Request) {
	if !strictAdmin(w, r) {
		return
	}
	var in struct {
		Note string `json:"note"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in); err != nil && !errors.Is(err, io.EOF) {
		platform.Error(w, 400, "Invalid request")
		return
	}
	in.Note = strings.TrimSpace(in.Note)
	if len(in.Note) > 200 || strings.ContainsAny(in.Note, "\r\n\t") {
		platform.Error(w, 400, "The note is one line of up to 200 characters")
		return
	}
	ctx, env, u := r.Context(), r.PathValue("id"), platform.CurrentUser(r)
	name, agent, _, err := m.managedServer(ctx, env)
	if err != nil {
		answer(w, err)
		return
	}
	b, err := m.takeBackup(ctx, env, name, agent, "manual", u.Username, in.Note)
	if err != nil {
		_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "crowdsec.backup", env, "failed", map[string]any{"message": clip(err.Error(), 300)}))
		platform.Error(w, 502, "Could not back CrowdSec up: "+clip(err.Error(), 300))
		return
	}
	platform.JSON(w, 201, b)
}

// backupLoop runs scheduled backups apart from the poll loop, so a slow
// backup never holds back polling or the request housekeeping.
func (m *Module) backupLoop(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		m.backupsDue(ctx)
		m.checkCopies(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// backupsPerRound bounds one round of scheduled backups.
const backupsPerRound = 5

// backupsDue backs up the Servers whose last scheduled or manual backup is
// older than the settings ask: those tried longest ago first, a few at a
// time, each within its own time limit and in the Server's tenant. A
// Server failing again is retried after an hour; repeated failures raise
// an alert, and an agent too old to back up is reported once.
func (m *Module) backupsDue(ctx context.Context) {
	if m.Backup == nil {
		return
	}
	s, err := m.Settings(ctx)
	if err != nil || !s.BackupSchedule {
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT t.id,t.name,t.agent FROM (`+m.eligible()+`) t(id,name,agent)
 JOIN crowdsec_servers s ON s.environment_id::text=t.id AND s.state='ok'
 WHERE NOT s.backup_old_agent
 AND NOT EXISTS(SELECT 1 FROM crowdsec_backups b WHERE b.environment_id::text=t.id AND b.reason IN ('scheduled','manual') AND b.created_at > $1)
 AND (s.backup_attempt_at IS NULL OR s.backup_attempt_at < $2)
 ORDER BY s.backup_attempt_at NULLS FIRST, t.name LIMIT $3`,
		m.now().Add(-time.Duration(s.BackupHours)*time.Hour), m.now().Add(-time.Hour), backupsPerRound)
	if err != nil {
		return
	}
	var due []target
	for rows.Next() {
		var t target
		if rows.Scan(&t.ID, &t.Name, &t.Agent) == nil {
			due = append(due, t)
		}
	}
	rows.Close()
	for _, t := range due {
		if ctx.Err() != nil {
			return
		}
		bctx, cancel := context.WithTimeout(m.serverTenant(ctx, t.ID), planBackupTimeout)
		_, err := m.takeBackup(bctx, t.ID, t.Name, t.Agent, "scheduled", "WeManageIt", "")
		cancel()
		if ctx.Err() != nil {
			return
		}
		m.backupOutcome(ctx, t, err, s)
	}
}

// backupOutcome records how a scheduled backup ended: an alert after
// BackupFailAlert failures in a row (resolved by the next backup), and an
// agent too old to back up reported once and left out until it changes.
func (m *Module) backupOutcome(ctx context.Context, t target, err error, s Settings) {
	key := "crowdsec:backup:" + t.ID
	if err == nil {
		m.resolve(ctx, key, "CrowdSec is backed up again")
		return
	}
	slog.WarnContext(ctx, "CrowdSec: scheduled backup failed", "server_id", t.ID, "server", t.Name, "error", err)
	if strings.Contains(err.Error(), "predates") {
		tag, _ := m.DB.Exec(ctx, `UPDATE crowdsec_servers SET backup_old_agent=true WHERE environment_id::text=$1 AND NOT backup_old_agent`, t.ID)
		if tag.RowsAffected() > 0 {
			_ = m.raise(ctx, alerts.Event{Key: key, Type: alerts.CrowdSecBackupFailed, Level: "warning", EnvironmentID: t.ID, ResourceKind: "environment", ResourceID: t.ID, ResourceName: t.Name,
				Title:   "CrowdSec on " + t.Name + " is not backed up",
				Message: "Its agent is too old to back CrowdSec up; upgrade the agent. Scheduled backups skip this Server until then."})
		}
		return
	}
	var failures int
	_ = m.DB.QueryRow(ctx, `SELECT backup_failures FROM crowdsec_servers WHERE environment_id::text=$1`, t.ID).Scan(&failures)
	if failures >= s.BackupFailAlert {
		_ = m.raise(ctx, alerts.Event{Key: key, Type: alerts.CrowdSecBackupFailed, Level: "warning", EnvironmentID: t.ID, ResourceKind: "environment", ResourceID: t.ID, ResourceName: t.Name,
			Title:   fmt.Sprintf("CrowdSec backups on %s failed %d times in a row", t.Name, failures),
			Message: "The last attempt said: " + clip(err.Error(), 300),
			Details: map[string]string{"failures": strconv.Itoa(failures)}})
	}
}

// pruneBackups keeps the newest keep scheduled and manual backups of a
// Server, and backups taken before changes for 30 days, at most
// beforeKeep of them (and at least the newest 10, or beforeKeep when
// fewer). Past keep, a backup with a copy in a Backup Repository keeps
// only that copy, up to externalKeep backups; the bucket's objects are
// left to the repository's own lifecycle rules.
func (m *Module) pruneBackups(ctx context.Context, env string, keep, beforeKeep, externalKeep int) {
	m.keepOnlyCopies(ctx, env, keep)
	_, _ = m.DB.Exec(ctx, `DELETE FROM crowdsec_backups WHERE id IN (
 SELECT id FROM (SELECT id,reason,created_at,external_key,row_number() OVER (PARTITION BY reason='before-change' ORDER BY created_at DESC) n
  FROM crowdsec_backups WHERE environment_id::text=$1) x
 WHERE (reason<>'before-change' AND n>$2 AND (external_key='' OR (sealed<>'' AND external_missing) OR n>$2+$5)) OR (reason='before-change' AND (n>$4 OR (n>LEAST(10,$4) AND created_at < $3))))`, env, keep, m.now().Add(-30*24*time.Hour), beforeKeep, externalKeep)
}
