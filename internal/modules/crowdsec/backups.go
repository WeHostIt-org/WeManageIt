package crowdsec

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/crowdsecconf"
	"wemanageit/internal/fwrules"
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
	Files        []agentprotocol.CrowdSecBackupFile `json:"files"`
	Hub          []string                           `json:"hub"`
	Lists        map[string][]byte                  `json:"lists,omitempty"`
	Database     []byte                             `json:"database,omitempty"`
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
}

func backupBinding(id, env, tenantID string) string { return id + "|" + env + "|" + tenantID }

// takeBackup reads a backup through the agent and seals it at once.
func (m *Module) takeBackup(ctx context.Context, env, server, agent, reason, actor, note string) (Backup, error) {
	if m.Backup == nil || m.Vault == nil {
		return Backup{}, errors.New("This edition does not back up CrowdSec")
	}
	s, err := m.Settings(ctx)
	if err != nil {
		return Backup{}, err
	}
	bctx, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	res, err := m.Backup(bctx, agent, agentprotocol.CrowdSecBackupRequest{Database: s.BackupDatabase, Lists: s.BackupLists})
	if err != nil {
		return Backup{}, err
	}
	if !res.OK {
		return Backup{}, errors.New(firstNonEmpty(res.Message, "CrowdSec could not be backed up"))
	}
	a := backupArchive{Version: 1, Hub: res.Hub, Lists: res.Lists, Database: res.Database, DatabaseNote: res.DatabaseNote}
	manifest := []ManifestEntry{}
	for _, f := range res.Files {
		class, ok := crowdsecconf.Class(f.Path)
		if !ok {
			continue
		}
		a.Files = append(a.Files, f)
		manifest = append(manifest, ManifestEntry{Path: f.Path, Class: class, Size: len(f.Data), Sensitive: crowdsecconf.Sensitive(class)})
	}
	raw, err := json.Marshal(a)
	if err != nil {
		return Backup{}, err
	}
	var zipped bytes.Buffer
	zw := gzip.NewWriter(&zipped)
	_, _ = zw.Write(raw)
	if err = zw.Close(); err != nil {
		return Backup{}, err
	}
	lists := []string{}
	for k := range a.Lists {
		lists = append(lists, k)
	}
	sort.Strings(lists)
	b := Backup{ID: platform.ID(), Reason: reason, Files: len(manifest), Size: int64(zipped.Len()), Manifest: manifest, Note: clip(note, 200), CreatedBy: actor, CreatedAt: m.now(),
		Includes: map[string]any{"database": a.Database != nil, "databaseNote": a.DatabaseNote, "lists": lists, "hub": len(a.Hub)}}
	tid := tenant.Of(ctx).String()
	sealed := m.Vault.SealFor(backupPurpose, backupBinding(b.ID, env, tid), base64.StdEncoding.EncodeToString(zipped.Bytes()))
	rawIncludes, _ := json.Marshal(b.Includes)
	rawManifest, _ := json.Marshal(manifest)
	if _, err = m.DB.Exec(ctx, `INSERT INTO crowdsec_backups(id,environment_id,reason,files,size,includes,manifest,sealed,sealed_tenant,digest,note,created_by,created_at)
 VALUES($1,$2::uuid,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`, b.ID, env, reason, b.Files, b.Size, rawIncludes, rawManifest, sealed, tid, crowdsecconf.Sum(zipped.Bytes()), b.Note, actor, b.CreatedAt); err != nil {
		return Backup{}, err
	}
	_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: actor, Action: "crowdsec.backup", Resource: b.ID, Outcome: "success", Category: "execution",
		Details: map[string]any{"server": env, "serverName": server, "reason": reason, "files": b.Files, "database": a.Database != nil}})
	m.pruneBackups(ctx, env, s.BackupKeep)
	return b, nil
}

// openBackup opens a backup of a Server, only for the Server and tenant it
// was sealed for.
func (m *Module) openBackup(ctx context.Context, env, id string) (backupArchive, error) {
	var a backupArchive
	var sealed, tid, digest string
	err := m.DB.QueryRow(ctx, `SELECT sealed,sealed_tenant,digest FROM crowdsec_backups WHERE id::text=$1 AND environment_id::text=$2`, id, env).Scan(&sealed, &tid, &digest)
	if errors.Is(err, pgx.ErrNoRows) {
		return a, refuse(404, "No such backup for this Server")
	}
	if err != nil {
		return a, err
	}
	plain, legacy, err := m.Vault.OpenFor(backupPurpose, backupBinding(id, env, tid), sealed)
	if err != nil || legacy {
		return a, refuse(409, "This backup cannot be opened for this Server")
	}
	zipped, err := base64.StdEncoding.DecodeString(plain)
	if err != nil || crowdsecconf.Sum(zipped) != digest {
		return a, refuse(409, "This backup is damaged")
	}
	zr, err := gzip.NewReader(bytes.NewReader(zipped))
	if err != nil {
		return a, refuse(409, "This backup is damaged")
	}
	raw, err := io.ReadAll(io.LimitReader(zr, 256<<20))
	if err != nil || json.Unmarshal(raw, &a) != nil {
		return a, refuse(409, "This backup is damaged")
	}
	a.digest = digest
	return a, nil
}

// restoreFiles are the managed files a restore writes.
func restoreFiles(a backupArchive) []agentprotocol.CrowdSecFileChange {
	var out []agentprotocol.CrowdSecFileChange
	for _, f := range a.Files {
		if _, ok := crowdsecconf.Class(f.Path); ok {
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
	cfg, err := m.readConfig(ctx, agent, nil)
	if err != nil {
		return p, planBody{}, err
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
		pf := PlanFile{Path: f.Path, Change: "change", Sensitive: crowdsecconf.Sensitive(class)}
		if !exists {
			pf.Change = "add"
		}
		if pf.Sensitive {
			sensitive++
		} else if masked, _, err := crowdsecconf.MaskYAML(f.Data); err == nil {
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
	if missing := missingHub(a.Hub, cfg.Catalog); len(missing) > 0 {
		p.Warnings = append(p.Warnings, "Hub items the backup had are not installed now; install them with a hub plan: "+strings.Join(missing, ", "))
	}
	if len(a.Lists) > 0 {
		p.Effects = append(p.Effects, "Decisions, allowlists and registrations in the backup are kept for reference and not restored")
	}
	p.Reload = "reload"
	if in.Database {
		p.Database, p.Reload = true, "restart"
		p.Warnings = append(p.Warnings, "CrowdSec stops while its Local API database is replaced: decisions, alerts and registrations made since the backup are lost")
	}
	p.StateHash, p.Label = cfg.StateHash, "Restore the backup of "+m.backupTime(ctx, in.BackupID)
	return p, planBody{BackupID: in.BackupID, Digest: a.digest, Database: in.Database}, nil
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
	rows, err := m.DB.Query(r.Context(), `SELECT id::text,reason,files,size,includes,manifest,note,created_by,created_at FROM crowdsec_backups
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
		if rows.Scan(&b.ID, &b.Reason, &b.Files, &b.Size, &inc, &man, &b.Note, &b.CreatedBy, &b.CreatedAt) != nil {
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

// backupsDue backs up the Servers whose last scheduled or manual backup is
// older than the settings ask, a few at a time.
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
 WHERE NOT EXISTS(SELECT 1 FROM crowdsec_backups b WHERE b.environment_id::text=t.id AND b.reason IN ('scheduled','manual') AND b.created_at > $1)
 ORDER BY t.name LIMIT 5`, m.now().Add(-time.Duration(s.BackupHours)*time.Hour))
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
		if _, err := m.takeBackup(ctx, t.ID, t.Name, t.Agent, "scheduled", "WeManageIt", ""); err != nil && ctx.Err() == nil {
			slog.WarnContext(ctx, "CrowdSec: scheduled backup failed", "server_id", t.ID, "server", t.Name, "error", err)
		}
	}
}

// pruneBackups keeps the newest keep scheduled and manual backups of a
// Server, and backups taken before changes for 30 days (at least the
// newest 10).
func (m *Module) pruneBackups(ctx context.Context, env string, keep int) {
	_, _ = m.DB.Exec(ctx, `DELETE FROM crowdsec_backups WHERE id IN (
 SELECT id FROM (SELECT id,reason,created_at,row_number() OVER (PARTITION BY reason='before-change' ORDER BY created_at DESC) n
  FROM crowdsec_backups WHERE environment_id::text=$1) x
 WHERE (reason<>'before-change' AND n>$2) OR (reason='before-change' AND n>10 AND created_at < $3))`, env, keep, m.now().Add(-30*24*time.Hour))
}
