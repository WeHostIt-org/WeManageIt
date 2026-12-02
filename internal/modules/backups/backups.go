// Package backups takes gzip-compressed snapshots of Core's database into a
// directory on Core, keeps the newest of them and serves them for download.
// Snapshots run as database.backup executions, from the Backups page, a
// Procedure step or a Schedule; restoring is a CLI command run while Core
// is stopped (see docs/BACKUPS.md).
package backups

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/backup"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/procedures/steps"
	"wemanageit/internal/platform"
)

// TargetID is the Procedure target for Core's own database.
const TargetID = "00000000-0000-4000-8000-0000000000db"

// DefaultName names the procedure and schedule created once per installation.
const DefaultName = "Daily Core database backup"

// Pattern matches the snapshot files this module writes.
var Pattern = regexp.MustCompile(`^wemanageit-\d{8}-\d{6}(-\d{1,3})?\.sql\.gz$`)

type Module struct {
	DB      *pgxpool.Pool
	Jobs    *jobs.Module
	Dir     string
	Version string
	Now     func() time.Time
}

// Snapshot is one file in the backup directory.
type Snapshot struct {
	Name    string    `json:"name"`
	Size    int64     `json:"size"`
	Created time.Time `json:"created"`
	Version string    `json:"version"`
	Tables  int       `json:"tables"`
	Rows    int64     `json:"rows"`
	// Trigger is manual, procedure or cli.
	Trigger string `json:"trigger"`
	Actor   string `json:"actor"`
}

type Settings struct {
	Retention int `json:"retention"`
	Version   int `json:"version"`
}

// Schedule is a Schedule that runs a Procedure with a backup step.
type Schedule struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Expression string    `json:"expression"`
	Timezone   string    `json:"timezone"`
	Enabled    bool      `json:"enabled"`
	NextRun    time.Time `json:"nextRun"`
}

// Overview is everything the Backups page shows.
type Overview struct {
	Settings  Settings   `json:"settings"`
	Directory string     `json:"directory"`
	Snapshots []Snapshot `json:"snapshots"`
	Schedules []Schedule `json:"schedules"`
}

// Run is the database.backup execution payload.
type Run struct {
	Trigger string `json:"trigger"`
}

const schema = `CREATE TABLE backup_settings(singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),retention integer NOT NULL DEFAULT 14,
 default_procedure text NOT NULL DEFAULT 'pending' CHECK(default_procedure IN ('pending','created','skipped')),version integer NOT NULL DEFAULT 1);
INSERT INTO backup_settings DEFAULT VALUES;`

func New(ctx context.Context, db *pgxpool.Pool, queue *jobs.Module, dir, version string) (*Module, error) {
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.backups.schema'))`); err != nil {
		return nil, err
	}
	var applied bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM module_migrations WHERE module='backups' AND version=1)`).Scan(&applied); err != nil {
		return nil, err
	}
	if !applied {
		if _, err = tx.Exec(ctx, schema+`INSERT INTO module_migrations VALUES('backups',1);`); err != nil {
			return nil, err
		}
	}
	return &Module{DB: db, Jobs: queue, Dir: dir, Version: version}, tx.Commit(ctx)
}

func (m *Module) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Module) Register(mux *http.ServeMux) {
	m.Jobs.Handle("database.backup", m.execute)
	mux.HandleFunc("GET /api/backups", m.overview)
	mux.HandleFunc("POST /api/backups", m.create)
	mux.HandleFunc("PUT /api/backups/settings", m.saveSettings)
	mux.HandleFunc("GET /api/backups/{name}/download", m.download)
	mux.HandleFunc("DELETE /api/backups/{name}", m.remove)
}

// Run creates the default backup procedure once an administrator exists.
func (m *Module) Run(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		if err := m.EnsureDefault(ctx); err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "Backups: could not create the default backup procedure", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// EnsureDefault creates the daily backup Procedure and its Schedule (03:00
// UTC) the first time an active administrator exists to own them. It runs
// once per installation: a deleted default is not recreated.
func (m *Module) EnsureDefault(ctx context.Context) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var state string
	if err = tx.QueryRow(ctx, `SELECT default_procedure FROM backup_settings FOR UPDATE`).Scan(&state); err != nil || state != "pending" {
		return err
	}
	var owner string
	err = tx.QueryRow(ctx, `SELECT id FROM users WHERE role='admin' AND status='active' ORDER BY created_at,id LIMIT 1`).Scan(&owner)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var taken bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM procedures WHERE name=$1) OR EXISTS(SELECT 1 FROM schedules WHERE name=$1)`, DefaultName).Scan(&taken); err != nil {
		return err
	}
	if taken {
		_, err = tx.Exec(ctx, `UPDATE backup_settings SET default_procedure='skipped'`)
		if err == nil {
			err = tx.Commit(ctx)
		}
		return err
	}
	stages, _ := json.Marshal([]steps.Stage{{Name: "Back up", Steps: []steps.Step{{Action: "database.backup", Targets: []string{TargetID}, Tags: []string{}}}}})
	procedure, schedule := platform.ID(), platform.ID()
	if _, err = tx.Exec(ctx, `INSERT INTO procedures(id,name,description,definition,owner_id) VALUES($1,$2,$3,$4,$5)`, procedure, DefaultName,
		"Takes a gzip-compressed snapshot of Core's database and removes snapshots beyond the retention count. Add stages before or after it, or change its schedule.", stages, owner); err != nil {
		return err
	}
	now := m.now().UTC()
	next := time.Date(now.Year(), now.Month(), now.Day(), 3, 0, 0, 0, time.UTC)
	if !next.After(now) {
		next = next.AddDate(0, 0, 1)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO schedules(id,name,procedure_id,expression,timezone,missed_policy,enabled,next_run,owner_id) VALUES($1,$2,$3,'0 3 * * *','UTC','once',true,$4,$5)`, schedule, DefaultName, procedure, next, owner); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE backup_settings SET default_procedure='created'`); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES('system','backup.default-procedure',$1,'success')`, procedure); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// PrepareProcedure prepares a backup for a Procedure step.
func (m *Module) PrepareProcedure(ctx context.Context) (jobs.Prepared, error) {
	return jobs.Prepare("database.backup", "database-backup", "Back up the Core database", Run{Trigger: "procedure"})
}

// Targets lists Core's database for Procedures.
func (m *Module) Targets(context.Context) ([]steps.Target, error) {
	return []steps.Target{{ID: TargetID, Name: "Core database", Kind: "database", Tags: []string{}}}, nil
}

func (m *Module) settings(ctx context.Context) (Settings, error) {
	var s Settings
	err := m.DB.QueryRow(ctx, `SELECT retention,version FROM backup_settings`).Scan(&s.Retention, &s.Version)
	return s, err
}

// List returns the snapshots in the backup directory, newest first.
func List(dir string) ([]Snapshot, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return []Snapshot{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []Snapshot{}
	for _, e := range entries {
		if !e.Type().IsRegular() || !Pattern.MatchString(e.Name()) {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		s := Snapshot{Name: e.Name(), Size: info.Size(), Created: info.ModTime().UTC()}
		if b, err := os.ReadFile(filepath.Join(dir, e.Name()+".json")); err == nil {
			_ = json.Unmarshal(b, &s)
			s.Name, s.Size = e.Name(), info.Size()
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return order(out[i].Name) > order(out[j].Name) })
	return out, nil
}

// order is a sortable key for a snapshot name: its UTC time, then the number
// added to names taken within the same second.
func order(name string) string {
	const stamped = len("wemanageit-20060102-150405")
	base, suffix := strings.TrimSuffix(name, ".sql.gz"), 0
	if len(base) > stamped {
		fmt.Sscanf(base[stamped+1:], "%d", &suffix)
		base = base[:stamped]
	}
	return fmt.Sprintf("%s-%03d", base, suffix)
}

// Create writes a new snapshot into dir and returns it. The file appears
// under its final name only when complete.
func Create(ctx context.Context, conn *pgx.Conn, dir, version, trigger, actor string, now time.Time) (Snapshot, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Snapshot{}, err
	}
	tmp, err := os.CreateTemp(dir, ".snapshot-*.tmp")
	if err != nil {
		return Snapshot{}, err
	}
	defer os.Remove(tmp.Name())
	summary, err := backup.WriteGzip(ctx, conn, tmp, version)
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return Snapshot{}, err
	}
	stamp := now.UTC().Format("20060102-150405")
	name := "wemanageit-" + stamp + ".sql.gz"
	for i := 2; ; i++ {
		if _, err := os.Stat(filepath.Join(dir, name)); errors.Is(err, os.ErrNotExist) {
			break
		}
		if i > 999 {
			return Snapshot{}, errors.New("too many snapshots in one second")
		}
		name = fmt.Sprintf("wemanageit-%s-%d.sql.gz", stamp, i)
	}
	info, err := os.Stat(tmp.Name())
	if err != nil {
		return Snapshot{}, err
	}
	s := Snapshot{Name: name, Size: info.Size(), Created: summary.Created, Version: summary.Version, Tables: summary.Tables, Rows: summary.Rows, Trigger: trigger, Actor: actor}
	meta, _ := json.Marshal(s)
	if err = os.WriteFile(filepath.Join(dir, name+".json"), meta, 0o600); err != nil {
		return Snapshot{}, err
	}
	if err = os.Rename(tmp.Name(), filepath.Join(dir, name)); err != nil {
		os.Remove(filepath.Join(dir, name+".json"))
		return Snapshot{}, err
	}
	return s, nil
}

// Prune removes snapshots beyond the newest keep and returns their names.
func Prune(dir string, keep int) ([]string, error) {
	list, err := List(dir)
	if err != nil || keep < 1 || len(list) <= keep {
		return nil, err
	}
	removed := []string{}
	for _, s := range list[keep:] {
		if err := os.Remove(filepath.Join(dir, s.Name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return removed, err
		}
		os.Remove(filepath.Join(dir, s.Name+".json"))
		removed = append(removed, s.Name)
	}
	return removed, nil
}

func (m *Module) execute(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var in Run
	if json.Unmarshal(raw, &in) != nil {
		return errors.New("Invalid saved backup execution")
	}
	if m.Dir == "" {
		return errors.New("No backup directory is configured")
	}
	s, err := m.settings(ctx)
	if err != nil {
		return err
	}
	conn, err := m.DB.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	actor := ""
	if id := jobs.ExecutionID(ctx); id != "" {
		_ = m.DB.QueryRow(ctx, `SELECT actor FROM jobs WHERE id=$1`, id).Scan(&actor)
	}
	fmt.Fprintln(out, "Taking a snapshot of the Core database.")
	snapshot, err := Create(ctx, conn.Conn(), m.Dir, m.Version, in.Trigger, actor, m.now())
	if err != nil {
		return fmt.Errorf("The snapshot did not complete: %w", err)
	}
	fmt.Fprintf(out, "Wrote %s: %d tables, %d rows, %s.\n", snapshot.Name, snapshot.Tables, snapshot.Rows, size(snapshot.Size))
	removed, err := Prune(m.Dir, s.Retention)
	for _, name := range removed {
		fmt.Fprintf(out, "Removed %s (keeping the newest %d).\n", name, s.Retention)
	}
	if err != nil {
		return fmt.Errorf("The snapshot is saved, but older ones could not be removed: %w", err)
	}
	fmt.Fprintln(out, "Keep master.key from Core's data directory as well: another installation needs it to read the saved secrets.")
	return nil
}

func size(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d bytes", n)
}

func (m *Module) overview(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	// An administrator is signed in, so the default can be created now.
	_ = m.EnsureDefault(r.Context())
	s, err := m.settings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load backup settings")
		return
	}
	list, err := List(m.Dir)
	if err != nil {
		platform.Error(w, 500, "Could not read the backup directory: "+err.Error())
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT s.id,s.name,s.expression,s.timezone,s.enabled,s.next_run FROM schedules s JOIN procedures p ON p.id=s.procedure_id
 WHERE p.definition @> '[{"steps":[{"action":"database.backup"}]}]' ORDER BY s.name`)
	if err != nil {
		platform.Error(w, 500, "Could not load backup schedules")
		return
	}
	schedules, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Schedule, error) {
		var s Schedule
		err := row.Scan(&s.ID, &s.Name, &s.Expression, &s.Timezone, &s.Enabled, &s.NextRun)
		return s, err
	})
	if err != nil {
		platform.Error(w, 500, "Could not load backup schedules")
		return
	}
	platform.JSON(w, 200, Overview{Settings: s, Directory: m.Dir, Snapshots: list, Schedules: schedules})
}

func (m *Module) create(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	j, err := m.Jobs.Enqueue(r.Context(), platform.CurrentUser(r), "database.backup", "database-backup", "Back up the Core database", Run{Trigger: "manual"})
	jobs.Accepted(w, j, err)
}

func (m *Module) saveSettings(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Settings
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Retention < 1 || in.Retention > 365 {
		platform.Error(w, 400, "Keep from 1 to 365 snapshots")
		return
	}
	var out Settings
	err := m.DB.QueryRow(r.Context(), `UPDATE backup_settings SET retention=$1,version=version+1 WHERE version=$2 RETURNING retention,version`, in.Retention, in.Version).Scan(&out.Retention, &out.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 409, "Backup settings changed; reload and try again")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not save backup settings")
		return
	}
	platform.Audit(m.DB, r, "backup.settings", "retention", "success")
	platform.JSON(w, 200, out)
}

func (m *Module) file(w http.ResponseWriter, r *http.Request) (string, bool) {
	if !platform.RequireRole(w, r, "admin") {
		return "", false
	}
	name := r.PathValue("name")
	if !Pattern.MatchString(name) {
		platform.Error(w, 400, "Invalid snapshot name")
		return "", false
	}
	path := filepath.Join(m.Dir, name)
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		platform.Error(w, 404, "Snapshot not found")
		return "", false
	}
	return path, true
}

func (m *Module) download(w http.ResponseWriter, r *http.Request) {
	path, ok := m.file(w, r)
	if !ok {
		return
	}
	f, err := os.Open(path)
	if err != nil {
		platform.Error(w, 404, "Snapshot not found")
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		platform.Error(w, 500, "Could not read the snapshot")
		return
	}
	platform.Audit(m.DB, r, "backup.download", info.Name(), "success")
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+info.Name()+`"`)
	http.ServeContent(w, r, "", info.ModTime(), f)
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	path, ok := m.file(w, r)
	if !ok {
		return
	}
	if err := os.Remove(path); err != nil {
		platform.Error(w, 500, "Could not remove the snapshot")
		return
	}
	os.Remove(path + ".json")
	platform.Audit(m.DB, r, "backup.remove", filepath.Base(path), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
