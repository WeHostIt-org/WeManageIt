package backuppolicies

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/errsummary"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/procedures"
	"wemanageit/internal/modules/schedules"
	"wemanageit/internal/platform"
)

// definition is the stored part of a policy without secrets.
type definition struct {
	Sources   []Source                       `json:"sources"`
	Excludes  []string                       `json:"excludes"`
	Hooks     []Hook                         `json:"hooks"`
	Retention *agentprotocol.BackupRetention `json:"retention,omitempty"`
	Recovery  *Recovery                      `json:"recovery,omitempty"`
}

// validateRecovery checks a policy's interrupted-backup recovery.
func validateRecovery(r *Recovery) error {
	if r == nil {
		return nil
	}
	if r.Attempts < 1 || r.Attempts > 5 {
		return errors.New("Try an interrupted backup again 1–5 times")
	}
	if r.WaitMinutes < 1 || r.WaitMinutes > 1440 {
		return errors.New("Wait 1–1440 minutes for the server to reconnect")
	}
	return nil
}

// validateRetention checks a policy's retention; keeping nothing in
// particular means no retention.
func validateRetention(r *agentprotocol.BackupRetention) (*agentprotocol.BackupRetention, error) {
	if r == nil {
		return nil, nil
	}
	total := 0
	for _, n := range []int{r.Last, r.Hourly, r.Daily, r.Weekly, r.Monthly, r.Yearly} {
		if n < 0 || n > 10000 {
			return nil, errors.New("Keep 0–10000 snapshots of each kind")
		}
		total += n
	}
	if total == 0 {
		return nil, nil
	}
	return r, nil
}

func clean(s string) bool { return !strings.ContainsAny(s, "\x00\r\n") }

func absolute(p string) bool {
	if strings.HasPrefix(p, "/") {
		return path.Clean(p) == p
	}
	// A Windows drive path, such as C:\data, whatever Core runs on; the
	// agent reaches it through its backup mounts.
	if len(p) >= 3 && p[0]|0x20 >= 'a' && p[0]|0x20 <= 'z' && p[1] == ':' && (p[2] == '\\' || p[2] == '/') {
		s := strings.ReplaceAll(p, `\`, "/")
		return len(s) == 3 || path.Clean(s) == s
	}
	return false
}

// validateSources checks and normalizes sources and exclusions.
func validateSources(sources []Source, excludes []string) error {
	if len(sources) == 0 || len(sources) > 32 {
		return errors.New("Add 1–32 sources")
	}
	names := map[string]bool{}
	for i := range sources {
		s := &sources[i]
		s.Name = strings.TrimSpace(s.Name)
		if !namePattern.MatchString(s.Name) || names[s.Name] {
			return errors.New("Give each source a unique lowercase name of letters, digits, ., - and _ (up to 63)")
		}
		names[s.Name] = true
		kept := Source{Name: s.Name, Kind: s.Kind}
		switch s.Kind {
		case "path":
			if len(s.Paths) == 0 || len(s.Paths) > 32 {
				return fmt.Errorf("Source %s: add 1–32 paths", s.Name)
			}
			for _, p := range s.Paths {
				if len(p) > 4096 || !clean(p) || !absolute(p) || slices.Contains(kept.Paths, p) {
					return fmt.Errorf("Source %s: use distinct absolute paths without . or .. parts, such as /srv/app", s.Name)
				}
				kept.Paths = append(kept.Paths, p)
			}
		case "volume":
			if !volumePattern.MatchString(s.Volume) {
				return fmt.Errorf("Source %s: enter a Docker volume name", s.Name)
			}
			kept.Volume = s.Volume
		case "volumes":
			if len(s.Skip) > 256 {
				return fmt.Errorf("Source %s: leave out at most 256 volumes", s.Name)
			}
			for _, v := range s.Skip {
				if !volumePattern.MatchString(v) {
					return fmt.Errorf("Source %s: %q is not a Docker volume name", s.Name, v)
				}
			}
			kept.Skip = append([]string{}, s.Skip...)
		case "command":
			if strings.TrimSpace(s.Command) == "" || len(s.Command) > 4096 || !clean(s.Command) {
				return fmt.Errorf("Source %s: enter the command to run, such as pg_dumpall", s.Name)
			}
			if len(s.Args) > 64 {
				return fmt.Errorf("Source %s: use at most 64 arguments", s.Name)
			}
			for _, a := range s.Args {
				if len(a) > 4096 || strings.ContainsRune(a, 0) {
					return fmt.Errorf("Source %s: arguments are limited to 4096 characters", s.Name)
				}
			}
			if !filenamePattern.MatchString(s.Filename) {
				return fmt.Errorf("Source %s: name the file its output is saved as, such as database.sql", s.Name)
			}
			if s.Timeout < 0 || s.Timeout > 86400 {
				return fmt.Errorf("Source %s: use a timeout of 0–86400 seconds", s.Name)
			}
			kept.Command, kept.Args, kept.Filename, kept.Timeout = s.Command, append([]string{}, s.Args...), s.Filename, s.Timeout
		case "container":
			if err := validateContainerSource(s, &kept); err != nil {
				return err
			}
		case "machine":
			if err := validateMachineSource(s, &kept); err != nil {
				return err
			}
		default:
			return fmt.Errorf("Source %s: choose paths, a volume, every volume, a command, a container or the whole machine", s.Name)
		}
		*s = kept
	}
	if len(excludes) > 64 {
		return errors.New("Use at most 64 exclusion patterns")
	}
	for _, e := range excludes {
		if e == "" || len(e) > 1024 || !clean(e) {
			return errors.New("Exclusion patterns must be 1–1024 characters on one line")
		}
	}
	return nil
}

func validateHooks(hooks []Hook) error {
	if len(hooks) > 16 {
		return errors.New("Use at most 16 hooks")
	}
	names := map[string]bool{}
	for i := range hooks {
		h := &hooks[i]
		h.Name = strings.TrimSpace(h.Name)
		if !namePattern.MatchString(h.Name) || names[h.Name] {
			return errors.New("Give each hook a unique lowercase name of letters, digits, ., - and _ (up to 63)")
		}
		names[h.Name] = true
		if h.Phase != "pre" && h.Phase != "post" && h.Phase != "check" {
			return fmt.Errorf("Hook %s: run it before (pre) or after (post) the backup, or on restored data in restore tests (check)", h.Name)
		}
		if strings.TrimSpace(h.Command) == "" || len(h.Command) > 4096 || !clean(h.Command) {
			return fmt.Errorf("Hook %s: enter the command to run", h.Name)
		}
		if len(h.Args) > 64 {
			return fmt.Errorf("Hook %s: use at most 64 arguments", h.Name)
		}
		for _, a := range h.Args {
			if len(a) > 4096 || strings.ContainsRune(a, 0) {
				return fmt.Errorf("Hook %s: arguments are limited to 4096 characters", h.Name)
			}
		}
		if h.Args == nil {
			h.Args = []string{}
		}
		if h.Timeout == 0 {
			h.Timeout = 300
		}
		if h.Timeout < 1 || h.Timeout > 86400 {
			return fmt.Errorf("Hook %s: use a timeout of 1–86400 seconds", h.Name)
		}
		if h.OnFailure == "" {
			h.OnFailure = "fail"
		}
		if h.OnFailure != "fail" && h.OnFailure != "continue" {
			return fmt.Errorf("Hook %s: on failure, fail or continue", h.Name)
		}
	}
	return nil
}

// agentServer checks that an environment is a Docker server with an agent
// and returns its name.
func (m *Module) agentServer(ctx context.Context, id string) (string, error) {
	var name, endpoint, kind string
	if m.DB.QueryRow(ctx, `SELECT name,endpoint,kind FROM environments WHERE id::text=$1`, id).Scan(&name, &endpoint, &kind) != nil {
		return "", errors.New("Choose a server")
	}
	if !strings.HasPrefix(endpoint, "agent://") || kind != "docker" {
		return "", errors.New("Backup policies need a Linux server running the WeManageIt agent")
	}
	return name, nil
}

const policyColumns = `p.id,p.name,p.environment_id,e.name,p.enabled,p.definition,p.env,p.schedule,p.timezone,COALESCE(p.procedure_id::text,''),COALESCE(p.schedule_id::text,''),p.version,
 (SELECT s.next_run FROM schedules s WHERE s.id=p.schedule_id AND s.enabled)
 FROM backup_policies p JOIN environments e ON e.id=p.environment_id`

func (m *Module) scanPolicy(row pgx.Row) (Policy, map[string]string, error) {
	var p Policy
	var raw []byte
	var env string
	if err := row.Scan(&p.ID, &p.Name, &p.EnvironmentID, &p.Server, &p.Enabled, &raw, &env, &p.Schedule, &p.Timezone, &p.ProcedureID, &p.ScheduleID, &p.Version, &p.NextRun); err != nil {
		return p, nil, err
	}
	var d definition
	if err := json.Unmarshal(raw, &d); err != nil {
		return p, nil, err
	}
	p.Sources, p.Excludes, p.Hooks, p.Retention, p.Recovery = d.Sources, d.Excludes, d.Hooks, d.Retention, d.Recovery
	if p.Excludes == nil {
		p.Excludes = []string{}
	}
	if p.Hooks == nil {
		p.Hooks = []Hook{}
	}
	values, err := m.openEnv(env)
	if err != nil {
		return p, nil, err
	}
	p.EnvKeys = keys(values)
	return p, values, nil
}

// fill adds destinations and the last run.
func (m *Module) fill(ctx context.Context, p *Policy) error {
	p.Destinations = []Destination{}
	p.Healthcheck = m.healthcheck(ctx, p.ID)
	rows, err := m.DB.Query(ctx, `SELECT r.id,r.name FROM backup_policy_repositories l JOIN backup_repositories r ON r.id=l.repository_id WHERE l.policy_id=$1 ORDER BY l.priority`, p.ID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var d Destination
		if err = rows.Scan(&d.RepositoryID, &d.Name); err != nil {
			rows.Close()
			return err
		}
		p.Destinations = append(p.Destinations, d)
	}
	rows.Close()
	runs, err := m.runs(ctx, p.ID, 1, false)
	if err != nil {
		return err
	}
	if len(runs) > 0 {
		p.LastRun = &runs[0]
	}
	return nil
}

// Get loads a policy with its decrypted variables.
func (m *Module) Get(ctx context.Context, id string) (Policy, map[string]string, error) {
	p, env, err := m.scanPolicy(m.DB.QueryRow(ctx, `SELECT `+policyColumns+` WHERE p.id::text=$1`, id))
	if err == nil {
		err = m.fill(ctx, &p)
	}
	return p, env, err
}

func (m *Module) runs(ctx context.Context, policy string, limit int, results bool) ([]Run, error) {
	rows, err := m.DB.Query(ctx, `SELECT id,COALESCE(job_id::text,''),trigger,status,error,started_at,finished_at,added,removed,CASE WHEN $3 THEN result END
 FROM backup_runs WHERE policy_id::text=$1 ORDER BY started_at DESC LIMIT $2`, policy, limit, results)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		var r Run
		var added, removed, result []byte
		if err = rows.Scan(&r.ID, &r.JobID, &r.Trigger, &r.Status, &r.Error, &r.StartedAt, &r.FinishedAt, &added, &removed, &result); err != nil {
			return nil, err
		}
		r.Explained = errsummary.Explain(r.Error)
		_ = json.Unmarshal(added, &r.Added)
		_ = json.Unmarshal(removed, &r.Removed)
		if len(result) > 0 {
			_ = json.Unmarshal(result, &r.Result)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (m *Module) listPolicies(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+policyColumns+` ORDER BY p.name`)
	if err != nil {
		platform.Error(w, 500, "Could not load backup policies")
		return
	}
	out := []Policy{}
	for rows.Next() {
		p, _, err := m.scanPolicy(rows)
		if err != nil {
			rows.Close()
			platform.Error(w, 500, "Could not load backup policies")
			return
		}
		out = append(out, p)
	}
	rows.Close()
	servers := platform.Reaching(r, "read")
	for i := range out {
		if err = m.fill(r.Context(), &out[i]); err != nil {
			platform.Error(w, 500, "Could not load backup policies")
			return
		}
		out[i].hideServer(servers)
	}
	platform.JSON(w, 200, out)
}

func (m *Module) getPolicy(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	p, _, err := m.Get(r.Context(), r.PathValue("id"))
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Backup policy not found")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not load the backup policy")
		return
	}
	runs, err := m.runs(r.Context(), p.ID, 50, true)
	if err != nil {
		platform.Error(w, 500, "Could not load the policy's runs")
		return
	}
	p.hideServer(platform.Reaching(r, "read"))
	platform.JSON(w, 200, PolicyDetail{Policy: p, Runs: runs})
}

// checkInput checks a policy, fills in its defaults and returns its
// repositories in order. It changes nothing and does not reach the Server.
func (m *Module) checkInput(ctx context.Context, in *PolicyInput) ([]string, error) {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 60 {
		return nil, errors.New("Use a name up to 60 characters")
	}
	if in.Excludes == nil {
		in.Excludes = []string{}
	}
	if in.Hooks == nil {
		in.Hooks = []Hook{}
	}
	err := validateSources(in.Sources, in.Excludes)
	if err == nil {
		err = validateHooks(in.Hooks)
	}
	if err == nil {
		in.Retention, err = validateRetention(in.Retention)
	}
	if err == nil {
		err = validateRecovery(in.Recovery)
	}
	if err == nil {
		err = checkEnv(in.Env, func(k string) bool {
			return !strings.HasPrefix(k, "WMI_") && !strings.HasPrefix(k, "RESTIC_") && k != "PATH"
		})
	}
	if err != nil {
		return nil, err
	}
	if _, err = m.agentServer(ctx, in.EnvironmentID); err != nil {
		return nil, err
	}
	if len(in.Destinations) == 0 || len(in.Destinations) > 8 {
		return nil, errors.New("Choose 1–8 repositories to save to")
	}
	repositories := []string{}
	for _, d := range in.Destinations {
		if slices.Contains(repositories, d.RepositoryID) {
			return nil, errors.New("Choose each repository once")
		}
		repositories = append(repositories, d.RepositoryID)
	}
	var found int
	if err = m.DB.QueryRow(ctx, `SELECT count(*) FROM backup_repositories WHERE id::text=ANY($1)`, repositories).Scan(&found); err != nil || found != len(repositories) {
		return nil, errors.New("Choose existing repositories")
	}
	in.Schedule = strings.Join(strings.Fields(in.Schedule), " ")
	if in.Timezone == "" {
		in.Timezone = "UTC"
	}
	if in.Schedule != "" {
		if _, err = schedules.Next(in.Schedule, in.Timezone, m.now()); err != nil {
			return nil, err
		}
	}
	return repositories, nil
}

func (m *Module) savePolicy(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in PolicyInput
	if !platform.Decode(w, r, &in) {
		return
	}
	repositories, err := m.checkInput(r.Context(), &in)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	// The repositories must open from the policy's server: an empty one is
	// created by the first backup, but one whose password is wrong would
	// fail every run.
	warnings, err := m.checkPolicy(r.Context(), in.EnvironmentID, repositories)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	raw, _ := json.Marshal(definition{Sources: in.Sources, Excludes: in.Excludes, Hooks: in.Hooks, Retention: in.Retention, Recovery: in.Recovery})
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Backup policy storage unavailable")
		return
	}
	defer tx.Rollback(ctx)
	u := platform.CurrentUser(r)
	id := r.PathValue("id")
	version := 1
	var procedure, schedule *string
	if id == "" {
		id = platform.ID()
		_, err = tx.Exec(ctx, `INSERT INTO backup_policies(id,name,environment_id,enabled,definition,env,schedule,timezone,owner_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
			id, in.Name, in.EnvironmentID, in.Enabled, raw, m.sealEnv(mergeEnv(nil, in.Env)), in.Schedule, in.Timezone, u.ID)
	} else {
		var env string
		err = tx.QueryRow(ctx, `SELECT env,procedure_id::text,schedule_id::text FROM backup_policies WHERE id::text=$1 AND version=$2 FOR UPDATE`, id, in.Version).Scan(&env, &procedure, &schedule)
		if errors.Is(err, pgx.ErrNoRows) {
			platform.Error(w, 409, "This backup policy changed or was deleted; reload it")
			return
		}
		if err != nil {
			platform.Error(w, 500, "Could not load the backup policy")
			return
		}
		saved, err := m.openEnv(env)
		if err != nil {
			platform.Error(w, 500, err.Error())
			return
		}
		err = tx.QueryRow(ctx, `UPDATE backup_policies SET name=$2,environment_id=$3,enabled=$4,definition=$5,env=$6,schedule=$7,timezone=$8,owner_id=$9,version=version+1 WHERE id=$1 RETURNING version`,
			id, in.Name, in.EnvironmentID, in.Enabled, raw, m.sealEnv(mergeEnv(saved, in.Env)), in.Schedule, in.Timezone, u.ID).Scan(&version)
		if err == nil {
			_, err = tx.Exec(ctx, `DELETE FROM backup_policy_repositories WHERE policy_id=$1`, id)
		}
	}
	for i, repo := range repositories {
		if err == nil {
			_, err = tx.Exec(ctx, `INSERT INTO backup_policy_repositories(policy_id,repository_id,priority) VALUES($1,$2,$3)`, id, repo, i)
		}
	}
	if err == nil {
		err = m.syncSchedule(ctx, tx, id, in, u.ID, procedure, schedule)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		var conflict *nameConflict
		switch {
		case strings.Contains(err.Error(), "backup_policies_name_key"):
			platform.Error(w, 409, "Another backup policy already uses this name")
		case errors.As(err, &conflict):
			platform.Error(w, 409, conflict.Error())
		default:
			platform.Error(w, 500, "Could not save the backup policy")
		}
		return
	}
	platform.Audit(m.DB, r, "backup.policy.save", id, "success")
	platform.JSON(w, 200, map[string]any{"id": id, "version": version, "warnings": warnings})
}

type nameConflict struct{ name string }

func (e *nameConflict) Error() string {
	return "A Procedure or Schedule named \"" + e.name + "\" already exists; rename it or this policy"
}

// ScheduleName is the name of the Procedure and Schedule a policy manages.
func ScheduleName(policy string) string { return "Backup policy: " + policy }

// syncSchedule keeps the policy's Procedure and Schedule in step with it:
// created with a schedule, changed with it, removed without one.
func (m *Module) syncSchedule(ctx context.Context, tx pgx.Tx, id string, in PolicyInput, owner string, procedure, schedule *string) error {
	if in.Schedule == "" {
		if schedule != nil {
			if _, err := tx.Exec(ctx, `DELETE FROM schedules WHERE id::text=$1`, *schedule); err != nil {
				return err
			}
		}
		if procedure != nil {
			if _, err := tx.Exec(ctx, `DELETE FROM procedures WHERE id::text=$1`, *procedure); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `UPDATE backup_policies SET procedure_id=NULL,schedule_id=NULL WHERE id=$1`, id)
		return err
	}
	name := ScheduleName(in.Name)
	var taken bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM procedures WHERE name=$1 AND id::text IS DISTINCT FROM $2) OR EXISTS(SELECT 1 FROM schedules WHERE name=$1 AND id::text IS DISTINCT FROM $3)`,
		name, procedure, schedule).Scan(&taken); err != nil {
		return err
	}
	if taken {
		return &nameConflict{name}
	}
	stages, _ := json.Marshal([]procedures.Stage{{Name: "Back up", Steps: []procedures.Step{{Action: "backup.run", Targets: []string{id}, Tags: []string{}}}}})
	description := "Runs the backup policy " + in.Name + ". Its schedule is set on the policy; stages added here run with it."
	procedureID := ""
	if procedure != nil {
		tag, err := tx.Exec(ctx, `UPDATE procedures SET name=$2,version=version+1 WHERE id::text=$1`, *procedure, name)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 1 {
			procedureID = *procedure
		}
	}
	if procedureID == "" {
		procedureID = platform.ID()
		if _, err := tx.Exec(ctx, `INSERT INTO procedures(id,name,description,definition,owner_id) VALUES($1,$2,$3,$4,$5)`, procedureID, name, description, stages, owner); err != nil {
			return err
		}
	}
	next, err := schedules.Next(in.Schedule, in.Timezone, m.now())
	if err != nil {
		return err
	}
	scheduleID := ""
	if schedule != nil {
		tag, err := tx.Exec(ctx, `UPDATE schedules SET name=$2,procedure_id=$3,expression=$4,timezone=$5,enabled=$6,next_run=$7,owner_id=$8,version=version+1 WHERE id::text=$1`,
			*schedule, name, procedureID, in.Schedule, in.Timezone, in.Enabled, next, owner)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 1 {
			scheduleID = *schedule
		}
	}
	if scheduleID == "" {
		scheduleID = platform.ID()
		// A missed backup runs once when Core is back.
		if _, err = tx.Exec(ctx, `INSERT INTO schedules(id,name,procedure_id,expression,timezone,missed_policy,enabled,next_run,owner_id) VALUES($1,$2,$3,$4,$5,'once',$6,$7,$8)`,
			scheduleID, name, procedureID, in.Schedule, in.Timezone, in.Enabled, next, owner); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `UPDATE backup_policies SET procedure_id=$2,schedule_id=$3 WHERE id=$1`, id, procedureID, scheduleID)
	return err
}

func (m *Module) removePolicy(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 503, "Backup policy storage unavailable")
		return
	}
	defer tx.Rollback(ctx)
	var procedure, schedule *string
	err = tx.QueryRow(ctx, `SELECT procedure_id::text,schedule_id::text FROM backup_policies WHERE id::text=$1 FOR UPDATE`, r.PathValue("id")).Scan(&procedure, &schedule)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Backup policy not found")
		return
	}
	if err == nil {
		err = m.syncSchedule(ctx, tx, r.PathValue("id"), PolicyInput{}, "", procedure, schedule)
	}
	if err == nil {
		_, err = tx.Exec(ctx, `DELETE FROM backup_policies WHERE id::text=$1`, r.PathValue("id"))
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		platform.Error(w, 500, "Could not delete the backup policy")
		return
	}
	platform.Audit(m.DB, r, "backup.policy.delete", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// Prepare builds a backup.run execution.
func (m *Module) Prepare(ctx context.Context, id, trigger string) (jobs.Prepared, error) {
	var name string
	var version int
	if m.DB.QueryRow(ctx, `SELECT name,version FROM backup_policies WHERE id::text=$1`, id).Scan(&name, &version) != nil {
		return jobs.Prepared{}, errors.New("Backup policy not found")
	}
	return jobs.Prepare("backup.run", "backup-policy:"+id, "Back up "+name, Execution{ID: id, Trigger: trigger, Version: version})
}

// PrepareProcedure prepares a policy's backup for a Procedure step.
func (m *Module) PrepareProcedure(ctx context.Context, id string) (jobs.Prepared, error) {
	return m.Prepare(ctx, id, "procedure")
}

// Targets lists policies for Procedures, with their server's tags.
func (m *Module) Targets(ctx context.Context) ([]procedures.Target, error) {
	rows, err := m.DB.Query(ctx, `SELECT p.id::text,p.name || ' · ' || e.name,e.tags FROM backup_policies p JOIN environments e ON e.id=p.environment_id ORDER BY p.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []procedures.Target{}
	for rows.Next() {
		t := procedures.Target{Kind: "backup-policy"}
		if err = rows.Scan(&t.ID, &t.Name, &t.Tags); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (m *Module) run(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	p, err := m.Prepare(r.Context(), r.PathValue("id"), "manual")
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	j, err := m.Jobs.Enqueue(r.Context(), platform.CurrentUser(r), p.Kind, p.Resource, p.Label, p.Payload)
	jobs.Accepted(w, j, err)
}

// checkPolicy opens a policy's enabled repositories from its server. A
// repository that cannot be opened refuses the policy; when the server
// cannot check (offline, or an older agent), saving goes on with a
// warning.
func (m *Module) checkPolicy(ctx context.Context, environmentID string, repositories []string) ([]string, error) {
	warnings := []string{}
	dests := []agentprotocol.BackupDestination{}
	for _, id := range repositories {
		dest, enabled, err := m.destination(ctx, id)
		if err != nil {
			return nil, err
		}
		if enabled {
			dests = append(dests, dest)
		}
	}
	if len(dests) == 0 {
		return warnings, nil
	}
	checks, err := m.check(ctx, environmentID, dests)
	if err != nil {
		return append(warnings, "The repositories were not tested: "+err.Error()), nil
	}
	server, _ := m.agentServer(ctx, environmentID)
	for _, c := range checks {
		_, _ = m.DB.Exec(ctx, `UPDATE backup_repositories SET check_state=$2,check_message=$3,check_server=$4,checked_at=$5 WHERE id::text=$1`,
			c.ID, c.State, c.Message, server, m.now())
		switch c.State {
		case "wrong-password":
			return nil, fmt.Errorf("The repository %s already exists, and its password does not open it. Correct the repository's password", c.Name)
		case "unreachable":
			return nil, fmt.Errorf("The repository %s cannot be reached from %s: %s", c.Name, server, c.Message)
		case "uninitialized":
			warnings = append(warnings, "The repository "+c.Name+" is empty; the first backup creates it")
		}
	}
	return warnings, nil
}
