package backuppolicies

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

func toAgent(sources []Source) []agentprotocol.BackupSource {
	out := []agentprotocol.BackupSource{}
	for _, s := range sources {
		out = append(out, agentprotocol.BackupSource{Name: s.Name, Kind: s.Kind, Paths: s.Paths, Volume: s.Volume, Skip: s.Skip, Command: s.Command, Args: s.Args, Filename: s.Filename, Timeout: s.Timeout,
			Container: s.Container, Consistency: s.Consistency, PreExec: s.PreExec, PostExec: s.PostExec, IncludeImage: s.IncludeImage, Mode: s.Mode, Devices: s.Devices, Snapshot: s.Snapshot})
	}
	return out
}

// destination loads a repository as the agent receives it, with its
// secrets, and whether it is enabled.
func (m *Module) destination(ctx context.Context, id string) (agentprotocol.BackupDestination, bool, error) {
	var name, url, password, sealed, kind, passwordSecret string
	var config map[string]any
	var shared map[string]string
	var enabled bool
	var immutability string
	if err := m.DB.QueryRow(ctx, `SELECT name,url,password,env,kind,config,enabled,password_secret,shared_env,immutability FROM backup_repositories WHERE id::text=$1`, id).
		Scan(&name, &url, &password, &sealed, &kind, &config, &enabled, &passwordSecret, &shared, &immutability); err != nil {
		return agentprotocol.BackupDestination{}, false, errors.New("Could not load the repository")
	}
	var secret string
	var err error
	if passwordSecret != "" {
		if secret, err = m.sharedValue(ctx, passwordSecret); err != nil {
			return agentprotocol.BackupDestination{}, false, fmt.Errorf("The password of %s: %v", name, err)
		}
	} else if secret, err = m.Vault.Open(password); err != nil {
		return agentprotocol.BackupDestination{}, false, fmt.Errorf("Could not decrypt the password of %s", name)
	}
	values, err := m.openEnv(sealed)
	if err != nil {
		return agentprotocol.BackupDestination{}, false, err
	}
	if values, err = m.resolveShared(ctx, values, shared); err != nil {
		return agentprotocol.BackupDestination{}, false, fmt.Errorf("The variables of %s: %v", name, err)
	}
	// Variables and files the kind derives from its fields.
	dest, err := resolveDestination(kind, config, url)
	if err != nil {
		return agentprotocol.BackupDestination{}, false, fmt.Errorf("The repository %s: %v", name, err)
	}
	env, files := dest.prepare(values)
	return agentprotocol.BackupDestination{ID: id, Name: name, Repository: url, Password: secret, Env: env, Files: files,
		Immutability: effectiveImmutability(immutability, dest)}, enabled, nil
}

// spec builds the agent's backup task with the repositories' secrets.
// Disabled repositories are left out and listed in skipped.
func (m *Module) spec(ctx context.Context, p Policy, env map[string]string) (spec agentprotocol.Backup, skipped []string, err error) {
	spec = agentprotocol.Backup{Policy: p.ID, Name: p.Name, Host: p.Server, Sources: toAgent(p.Sources), Excludes: p.Excludes, Env: env, Retention: p.Retention}
	for _, h := range p.Hooks {
		spec.Hooks = append(spec.Hooks, agentprotocol.BackupHook{Name: h.Name, Phase: h.Phase, Command: h.Command, Args: h.Args, Timeout: h.Timeout, OnFailure: h.OnFailure})
	}
	for _, d := range p.Destinations {
		dest, enabled, err := m.destination(ctx, d.RepositoryID)
		if err != nil {
			return spec, nil, err
		}
		if !enabled {
			skipped = append(skipped, d.Name)
			continue
		}
		spec.Destinations = append(spec.Destinations, dest)
	}
	if len(spec.Destinations) == 0 {
		return spec, skipped, errors.New("Every repository of this policy is disabled")
	}
	return spec, skipped, nil
}

// check opens repositories from a server without changing them.
func (m *Module) check(ctx context.Context, environmentID string, dests []agentprotocol.BackupDestination) ([]agentprotocol.BackupCheck, error) {
	if m.Agent == nil {
		return nil, errors.New("Server agents are unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	var out bytes.Buffer
	if err := m.agent(ctx, environmentID, "check", agentprotocol.Backup{Name: "check", Destinations: dests}, &out); err != nil {
		return nil, err
	}
	checks := []agentprotocol.BackupCheck{}
	if json.Unmarshal(out.Bytes(), &checks) != nil || len(checks) != len(dests) {
		return nil, errors.New("The server's agent cannot check repositories; upgrade it")
	}
	return checks, nil
}

func (m *Module) preview(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in PreviewInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Excludes == nil {
		in.Excludes = []string{}
	}
	if err := validateSources(in.Sources, in.Excludes); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	server, err := m.agentServer(r.Context(), in.EnvironmentID)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if m.Agent == nil {
		platform.Error(w, 503, "Server agents are unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	var out bytes.Buffer
	if err = m.agent(ctx, in.EnvironmentID, "resolve", agentprotocol.Backup{Name: "preview", Host: server, Sources: toAgent(in.Sources), Excludes: in.Excludes}, &out); err != nil {
		// The server's own answer; 400 so proxies pass it through.
		platform.Error(w, 400, err.Error())
		return
	}
	items := []agentprotocol.BackupItem{}
	if json.Unmarshal(out.Bytes(), &items) != nil {
		platform.Error(w, 400, "The server's agent sent an invalid answer; upgrade it")
		return
	}
	platform.JSON(w, 200, items)
}

// resultCatcher passes output through and keeps the result line.
type resultCatcher struct {
	mu     sync.Mutex
	w      io.Writer
	buf    []byte
	result *agentprotocol.BackupResult
	// raw is the result line as the agent wrote it.
	raw []byte
}

func (c *resultCatcher) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.buf = append(c.buf, p...)
	for {
		i := bytes.IndexByte(c.buf, '\n')
		if i < 0 {
			break
		}
		if err := c.line(c.buf[:i+1]); err != nil {
			return len(p), err
		}
		c.buf = c.buf[i+1:]
	}
	if len(c.buf) > 1<<20 && !bytes.HasPrefix(c.buf, []byte(agentprotocol.BackupResultMarker)) {
		_, err := c.w.Write(c.buf)
		c.buf = nil
		return len(p), err
	}
	return len(p), nil
}

func (c *resultCatcher) line(b []byte) error {
	if rest, ok := bytes.CutPrefix(b, []byte(agentprotocol.BackupResultMarker)); ok {
		c.raw = bytes.Clone(rest)
		var r agentprotocol.BackupResult
		if json.Unmarshal(rest, &r) == nil {
			c.result = &r
		}
		return nil
	}
	_, err := c.w.Write(b)
	return err
}

func (c *resultCatcher) Flush() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.buf) > 0 {
		_ = c.line(c.buf)
		c.buf = nil
	}
}

// volumesOf lists the volumes "volumes" sources found, so the next run can
// report what was added or removed.
func volumesOf(p Policy, r *agentprotocol.BackupResult) []string {
	all := []string{}
	for _, item := range r.Items {
		i := slices.IndexFunc(p.Sources, func(s Source) bool { return s.Name == item.Source })
		if item.Kind == "volume" && i >= 0 && p.Sources[i].Kind == "volumes" && item.Target != "every volume" && !slices.Contains(all, item.Target) {
			all = append(all, item.Target)
		}
	}
	slices.Sort(all)
	return all
}

func difference(a, b []string) []string {
	out := []string{}
	for _, v := range a {
		if !slices.Contains(b, v) {
			out = append(out, v)
		}
	}
	return out
}

func (m *Module) execute(ctx context.Context, raw json.RawMessage, out io.Writer) (err error) {
	var in Execution
	if json.Unmarshal(raw, &in) != nil {
		return errors.New("Invalid backup execution")
	}
	p, env, err := m.Get(ctx, in.ID)
	if err != nil {
		return errors.New("The backup policy was deleted")
	}
	// The policy's health check hears of the start and the final outcome,
	// with the execution as the run ID; only a success reports success.
	rid := jobs.Current(ctx)
	if rid == "" {
		rid = platform.ID()
	}
	started, reported := time.Now(), false
	defer func() {
		if reported {
			return
		}
		status, message := "failed", ""
		if err != nil {
			message = err.Error()
		}
		if ctx.Err() != nil {
			status, message = "cancelled", "The execution was cancelled"
		}
		m.pingOutcome(ctx, p, rid, status, message, started, out)
	}()
	if m.Agent == nil {
		return errors.New("Server agents are unavailable")
	}
	var job any
	if id := jobs.Current(ctx); id != "" {
		job = id
	}
	// Hold the policy's repositories, waiting for other work on them, then
	// check the policy again: it may have changed or gone meanwhile.
	start, held := time.Now(), []string{}
	for attempt := 0; ; attempt++ {
		missing := []string{}
		for _, d := range p.Destinations {
			if !slices.Contains(held, d.RepositoryID) {
				missing = append(missing, d.RepositoryID)
			}
		}
		if len(missing) == 0 {
			break
		}
		if attempt > 0 {
			fmt.Fprintln(out, "The policy's repositories changed while this run waited; holding the new ones too.")
		}
		if attempt == 3 {
			return errors.New("The policy's repositories kept changing while this run waited; run it again")
		}
		if err := m.holdRepositories(ctx, missing, start, out); err != nil {
			// The policy's history shows why this run did not happen.
			_, _ = m.DB.Exec(context.WithoutCancel(ctx), `INSERT INTO backup_runs(id,policy_id,job_id,trigger,status,error,finished_at) VALUES($1,$2,$3,$4,'failed',$5,now())`,
				platform.ID(), p.ID, job, in.Trigger, err.Error())
			return err
		}
		held = append(held, missing...)
		if p, env, err = m.Get(ctx, in.ID); err != nil {
			return errors.New("The backup policy was deleted while this run waited")
		}
	}
	if !p.Enabled && in.Trigger != "manual" {
		return errors.New("The backup policy is disabled. Enable it to run it from Procedures and its schedule")
	}
	if in.Version != 0 && p.Version != in.Version {
		fmt.Fprintf(out, "The policy changed since this run was queued (version %d, now %d); this run uses the current version.\n", in.Version, p.Version)
	}
	spec, skipped, err := m.spec(ctx, p, env)
	if err != nil {
		return err
	}
	if err = m.applyHolds(ctx, p, &spec, out); err != nil {
		return err
	}
	outcome := runOutcome{}
	attempts := 1
	if p.Recovery != nil {
		attempts += p.Recovery.Attempts
	}
	if perr := m.ping(ctx, p.ID, "start", rid, fmt.Sprintf("Backing up %s on %s (%s).", p.Name, p.Server, in.Trigger)); perr != nil {
		fmt.Fprintln(out, perr)
	}
	for attempt := 1; ; attempt++ {
		if outcome, err = m.runOnce(ctx, p, spec, skipped, in.Trigger, job, out); err != nil {
			return err
		}
		if !outcome.interrupted || p.Recovery == nil {
			break
		}
		if attempt == attempts {
			outcome.message = fmt.Sprintf("Interrupted %d times; no more attempts. %s", attempt, outcome.message)
			fmt.Fprintln(out, outcome.message)
			break
		}
		wait := time.Duration(p.Recovery.WaitMinutes) * time.Minute
		fmt.Fprintf(out, "%s. Waiting up to %s for %s to reconnect, then trying again (attempt %d of %d).\n", outcome.message, wait, p.Server, attempt+1, attempts)
		// Not a failure yet, and not a success: only logged.
		if perr := m.ping(ctx, p.ID, "log", rid, fmt.Sprintf("%s. Trying again when %s reconnects (attempt %d of %d).", outcome.message, p.Server, attempt+1, attempts)); perr != nil {
			fmt.Fprintln(out, perr)
		}
		if !m.awaitOnline(ctx, p.EnvironmentID, wait) {
			if ctx.Err() != nil {
				return errors.New("Canceled while waiting for " + p.Server + " to reconnect")
			}
			outcome.message = fmt.Sprintf("%s did not reconnect within %s after the backup was interrupted; no more attempts", p.Server, wait)
			fmt.Fprintln(out, outcome.message)
			break
		}
		fmt.Fprintf(out, "%s reconnected.\n", p.Server)
		// The next attempt uses the policy as it is now.
		if p, env, err = m.Get(ctx, in.ID); err != nil {
			return errors.New("The backup policy was deleted while this run waited")
		}
		if spec, skipped, err = m.spec(ctx, p, env); err != nil {
			return err
		}
		if err = m.applyHolds(ctx, p, &spec, out); err != nil {
			return err
		}
	}
	status, message := outcome.status, outcome.message
	if outcome.interrupted && p.Recovery != nil {
		// The policy's history shows why no more attempts were made.
		if _, err := m.DB.Exec(context.WithoutCancel(ctx), `UPDATE backup_runs SET error=$2 WHERE id=$1`, outcome.id, message); err != nil {
			return err
		}
	}
	reported = true
	m.pingOutcome(ctx, p, rid, status, message, started, out)
	m.notifyRun(ctx, p, outcome.id, status, message)
	switch status {
	case "succeeded":
		fmt.Fprintln(out, "Backup complete.")
		return nil
	case "partial":
		return errors.New("The backup was only partly saved: " + message)
	}
	if message == "" {
		message = "The backup failed"
	}
	return errors.New(message)
}

// runOutcome is one attempt of a backup run: its status and message, and
// whether the connection to the server's agent was lost during it.
type runOutcome struct {
	id, status, message string
	interrupted         bool
}

// runOnce runs a policy's backup once and records the run.
func (m *Module) runOnce(ctx context.Context, p Policy, spec agentprotocol.Backup, skipped []string, trigger string, job any, out io.Writer) (outcome runOutcome, err error) {
	runID := platform.ID()
	if _, err = m.DB.Exec(ctx, `INSERT INTO backup_runs(id,policy_id,job_id,trigger,status) VALUES($1,$2,$3,$4,'running')`, runID, p.ID, job, trigger); err != nil {
		return outcome, err
	}
	names := []string{}
	for _, d := range spec.Destinations {
		names = append(names, d.Name)
	}
	fmt.Fprintf(out, "Policy %s: %d sources on %s to %s.\n", p.Name, len(p.Sources), p.Server, strings.Join(names, ", "))
	if len(skipped) > 0 {
		fmt.Fprintf(out, "Disabled repositories left out: %s.\n", strings.Join(skipped, ", "))
	}
	catcher := &resultCatcher{w: out}
	agentErr := m.agent(ctx, p.EnvironmentID, "run", spec, catcher)
	catcher.Flush()
	result := catcher.result
	status, message := "failed", ""
	if result != nil {
		status, message = result.Status, result.Error
		if message == "" && status != "succeeded" {
			failures := []string{}
			for _, d := range result.Destinations {
				if d.Status != "succeeded" {
					failures = append(failures, d.Name+": "+d.Error)
				}
			}
			message = strings.Join(failures, "; ")
		}
	} else if agentErr != nil {
		message = agentErr.Error()
	} else {
		message = "The server's agent did not report a result; upgrade it"
	}
	// The connection was lost when the operation ended without a result
	// while the execution itself still runs: its stream was cut, or Core
	// lost track of it when the server went offline or its agent stopped
	// reporting (the outcome is unknown, so the backup may have run partly).
	interrupted := result == nil && ctx.Err() == nil && (errors.Is(agentErr, context.Canceled) || errors.Is(agentErr, agentprotocol.ErrOutcomeUnknown))
	if interrupted {
		status, message = "interrupted", "The connection to "+p.Server+" was lost during the backup"
	}
	// Compare the volumes found with the last run that found them.
	added, removed := []string{}, []string{}
	var volumes any
	if result != nil {
		current := volumesOf(p, result)
		volumes, _ = json.Marshal(current)
		var previous []byte
		err = m.DB.QueryRow(ctx, `SELECT volumes FROM backup_runs WHERE policy_id=$1 AND id<>$2 AND volumes IS NOT NULL ORDER BY started_at DESC LIMIT 1`, p.ID, runID).Scan(&previous)
		var before []string
		if err == nil && json.Unmarshal(previous, &before) == nil {
			added, removed = difference(current, before), difference(before, current)
		}
		if len(added) > 0 {
			fmt.Fprintf(out, "New volumes since the last backup: %s.\n", strings.Join(added, ", "))
		}
		if len(removed) > 0 {
			fmt.Fprintf(out, "Volumes no longer on %s since the last backup: %s. Their snapshots are kept.\n", p.Server, strings.Join(removed, ", "))
		}
		for _, d := range result.Destinations {
			var bytesAdded int64
			saved := 0
			for _, s := range d.Snapshots {
				bytesAdded += s.BytesAdded
				if s.Status != "failed" {
					saved++
				}
			}
			line := fmt.Sprintf("%s: %s, %d of %d sources saved, %s added", d.Name, d.Status, saved, len(d.Snapshots), size(bytesAdded))
			if d.Error != "" {
				line += " (" + d.Error + ")"
			}
			fmt.Fprintln(out, line)
			if r := d.Retention; r != nil {
				switch r.Status {
				case "applied":
					fmt.Fprintf(out, "%s: retention kept %d snapshots and forgot %d%s.\n", d.Name, r.Kept, len(r.Forgotten), map[bool]string{true: ", pruned", false: ""}[r.Pruned])
				case "skipped":
					fmt.Fprintf(out, "%s: retention skipped: %s.\n", d.Name, r.Reason)
				default:
					fmt.Fprintf(out, "%s: retention failed: %s\n", d.Name, r.Error)
					if status == "succeeded" {
						status = "partial"
					}
					message = strings.TrimPrefix(message+"; ", "; ") + d.Name + " retention: " + r.Error
				}
				// Forgotten snapshots leave the catalog.
				if len(r.Forgotten) > 0 {
					if _, err := m.DB.Exec(context.WithoutCancel(ctx), `DELETE FROM backup_snapshots WHERE repository_id::text=$1 AND snapshot=ANY($2)`, d.ID, r.Forgotten); err != nil {
						return outcome, err
					}
				}
			}
		}
	}
	resultJSON, _ := json.Marshal(result)
	if result == nil {
		resultJSON = nil
	}
	addedJSON, _ := json.Marshal(added)
	removedJSON, _ := json.Marshal(removed)
	// Record the outcome even when the execution was canceled.
	if _, err = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE backup_runs SET status=$2,error=$3,finished_at=now(),result=$4,volumes=$5,added=$6,removed=$7 WHERE id=$1`,
		runID, status, message, resultJSON, volumes, addedJSON, removedJSON); err != nil {
		return outcome, err
	}
	if m.RunEnded != nil {
		m.RunEnded(status)
	}
	if m.Finished != nil {
		m.Finished(context.WithoutCancel(ctx), p, runID, status, message)
	}
	// The catalog follows what the run and its retention changed.
	if result != nil {
		ours := []string{}
		for _, d := range result.Destinations {
			for _, s := range d.Snapshots {
				if s.ID != "" {
					ours = append(ours, s.ID)
				}
			}
		}
		var jobID *string
		if id := jobs.Current(ctx); id != "" {
			jobID = &id
		}
		if err := m.syncCatalog(ctx, p.EnvironmentID, spec.Destinations, ours, &runID, jobID, "", out); err != nil {
			fmt.Fprintln(out, err)
		}
	}
	return runOutcome{id: runID, status: status, message: message, interrupted: interrupted}, nil
}

func size(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GiB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

// Recent returns the newest successful run, within maxAge, of a policy that
// backs up a server. With runFirst it runs the server's first enabled
// policy when there is none; remediation relies on it before changes.
func (m *Module) Recent(ctx context.Context, environmentID string, maxAge time.Duration, runFirst bool, out io.Writer) (policy, name, run string, at time.Time, ran bool, err error) {
	find := func() error {
		return m.DB.QueryRow(ctx, `SELECT p.id::text,p.name,r.id::text,r.finished_at FROM backup_runs r JOIN backup_policies p ON p.id=r.policy_id
 WHERE p.environment_id::text=$1 AND r.status='succeeded' AND r.finished_at>$2 ORDER BY r.finished_at DESC LIMIT 1`, environmentID, time.Now().Add(-maxAge)).Scan(&policy, &name, &run, &at)
	}
	if err = find(); err == nil || !errors.Is(err, pgx.ErrNoRows) {
		return
	}
	if !runFirst {
		return "", "", "", at, false, fmt.Errorf("no successful backup of this server in the last %s", maxAge)
	}
	var id string
	if err = m.DB.QueryRow(ctx, `SELECT id::text FROM backup_policies WHERE environment_id::text=$1 AND enabled ORDER BY name LIMIT 1`, environmentID).Scan(&id); err != nil {
		return "", "", "", at, false, errors.New("no enabled backup policy backs up this server")
	}
	p, err := m.Prepare(ctx, id, "manual")
	if err != nil {
		return
	}
	fmt.Fprintln(out, "  Backing up the server first.")
	if err = m.Jobs.RunNow(ctx, p, out); err != nil {
		return "", "", "", at, false, fmt.Errorf("the backup failed: %w", err)
	}
	err = find()
	return policy, name, run, at, true, err
}

// awaitOnline waits up to wait for a server's agent to be connected.
func (m *Module) awaitOnline(ctx context.Context, id string, wait time.Duration) bool {
	if m.Online == nil {
		return false
	}
	deadline := time.Now().Add(wait)
	for {
		if m.Online(ctx, id) {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(pollInterval):
		}
	}
}
