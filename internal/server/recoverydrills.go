package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/modules/backuppolicies"
	"wemanageit/internal/modules/cloud"
	"wemanageit/internal/modules/recovery"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"

	"github.com/jackc/pgx/v5"
)

// wireDrills gives recovery drills (RO4) what they use: the Servers' tags
// to show a drill target is set apart, snapshot times for measured RPO,
// the executors a drill may use (each acting on the drill target only) and
// the cleanup of what a drill made there.
func (s recoveryRunSources) wireDrills(m *recovery.Module) {
	m.DrillServer = func(ctx context.Context, id string) (string, []string, bool) {
		var name string
		var tags []string
		err := s.db.QueryRow(ctx, `SELECT name,COALESCE(tags,'{}') FROM environments WHERE id::text=$1`, id).Scan(&name, &tags)
		return name, tags, err == nil
	}
	m.DrillExecutors = map[string]recovery.Executor{}
	if s.policies != nil && s.has("backuppolicies") {
		m.SnapshotTime = func(ctx context.Context, id string) (time.Time, bool) {
			var at time.Time
			err := s.db.QueryRow(ctx, `SELECT time FROM backup_snapshots WHERE id::text=$1`, id).Scan(&at)
			return at, err == nil
		}
		m.DrillExecutors[recovery.StepRestore] = drillRestoreExecutor{s: s}
		m.BackupSource = func(ctx context.Context, id string) bool {
			var yes bool
			err := s.db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM backup_policies WHERE environment_id::text=$1)`, id).Scan(&yes)
			return err != nil || yes
		}
		m.CleanDrill = s.cleanDrill
	}
	if s.agents != nil {
		// The engine gives a drill's checks the drill target's Server.
		m.DrillExecutors[recovery.StepCheck] = checkExecutor{s: s}
	}
	if s.approvals != nil && s.has("approvals") {
		m.DrillExecutors[recovery.StepApproval] = approvalExecutor{s: s}
	}
	if s.policies != nil && s.has("backuppolicies") || s.proxmox != nil && s.has("proxmox") {
		m.DrillExecutors[recovery.StepVerify] = verifyExecutor{s: s}
	}
	// Cloud drill targets create an ephemeral server per drill through
	// Cloud; Docker ones a sandbox through the host's agent (WMI-1483).
	if s.cloud != nil && s.has("cloud") {
		m.Ephemeral = ephemeralServers{s.cloud}
	}
	// A drill shows its Server cannot reach production, and never uses
	// what serves production only (WMI-1484).
	if s.agents != nil {
		m.Reach = func(ctx context.Context, server string, eps []recovery.ReachEndpoint) ([]recovery.ReachEndpoint, int, error) {
			req := agentprotocol.DrillReachRequest{Targets: make([]agentprotocol.ReachTarget, 0, len(eps))}
			for _, e := range eps {
				req.Targets = append(req.Targets, agentprotocol.ReachTarget{Address: e.Address, Port: e.Port})
			}
			res, err := s.agents.DrillReach(ctx, server, req)
			if err != nil {
				return nil, 0, err
			}
			if res.State != "ok" {
				return nil, 0, errors.New(res.Message)
			}
			out := make([]recovery.ReachEndpoint, 0, len(res.Reachable))
			for _, e := range res.Reachable {
				out = append(out, recovery.ReachEndpoint{Address: e.Address, Port: e.Port})
			}
			return out, res.Checked, nil
		}
		m.PeerAddresses = s.agents.ServerPeerAddresses
	}
	if s.policies != nil && s.has("backuppolicies") {
		m.PolicyRepositories = func(ctx context.Context, policy string) []string {
			rows, err := s.db.Query(ctx, `SELECT repository_id::text FROM backup_policy_repositories WHERE policy_id::text=$1`, policy)
			if err != nil {
				return nil
			}
			ids, _ := pgx.CollectRows(rows, pgx.RowTo[string])
			return ids
		}
	}
	m.ProductionOptions = func(ctx context.Context) recovery.ProductionOptionLists {
		list := func(sql string, args ...any) []recovery.CatalogEntry {
			out := []recovery.CatalogEntry{}
			rows, err := s.db.Query(ctx, sql, args...)
			if err != nil {
				return out
			}
			defer rows.Close()
			for rows.Next() {
				var e recovery.CatalogEntry
				if rows.Scan(&e.ID, &e.Name) == nil {
					out = append(out, e)
				}
			}
			return out
		}
		var o recovery.ProductionOptionLists
		if s.has("connresources") {
			o.Credentials = list(`SELECT id::text,name FROM connection_resources WHERE tenant_id=$1 ORDER BY lower(name) LIMIT 1000`, int64(tenant.Of(ctx)))
		}
		if s.has("backuppolicies") {
			o.Repositories = list(`SELECT id::text,name FROM backup_repositories ORDER BY lower(name) LIMIT 1000`)
		}
		if s.has("proxmox") {
			o.Integrations = list(`SELECT id::text,name FROM proxmox_integrations ORDER BY lower(name) LIMIT 1000`)
		}
		if s.has("cloud") {
			o.CloudConnections = list(`SELECT id::text,name FROM cloud_providers ORDER BY lower(name) LIMIT 1000`)
		}
		return o
	}
	if s.has("backuppolicies") {
		m.SnapshotRepository = func(ctx context.Context, id string) string {
			var repo string
			_ = s.db.QueryRow(ctx, `SELECT COALESCE(repository_id::text,'') FROM backup_snapshots WHERE id::text=$1`, id).Scan(&repo)
			return repo
		}
	}
	if s.agents != nil && s.has("containers") {
		m.Sandbox = func(ctx context.Context, server, op, run, image string) (recovery.SandboxState, error) {
			res, err := s.agents.DrillSandbox(ctx, server, agentprotocol.DrillSandboxRequest{Op: op, Run: run, Image: image})
			if err != nil {
				return recovery.SandboxState{}, err
			}
			if res.State != "ok" {
				return recovery.SandboxState{Message: res.Message}, errors.New(res.Message)
			}
			return recovery.SandboxState{Isolated: res.Isolated(), Gone: res.Gone, Message: res.Message}, nil
		}
	}
}

// ephemeralServers is Cloud for Recovery's cloud drill targets.
type ephemeralServers struct{ c *cloud.Module }

func (e ephemeralServers) Request(ctx context.Context, u platform.User, spec recovery.EphemeralSpec) (string, error) {
	return e.c.RequestDrillServer(ctx, u, cloud.DrillServerSpec{Connection: spec.Connection, Type: spec.Type, Location: spec.Location, Image: spec.Image, Name: spec.Name, RunID: spec.RunID})
}

func (e ephemeralServers) State(ctx context.Context, id string) (recovery.EphemeralState, bool) {
	d, ok := e.c.DrillServerState(ctx, id)
	return recovery.EphemeralState{State: d.State, ServerID: d.ServerID, Message: d.Message, Monthly: d.Monthly, Currency: d.Currency}, ok
}

func (e ephemeralServers) Remove(ctx context.Context, u platform.User, id, runID string) (bool, error) {
	return e.c.RemoveDrillServer(ctx, u, id, runID)
}

func (e ephemeralServers) Connection(ctx context.Context, id string) (string, string, bool) {
	return e.c.DrillConnection(ctx, id)
}

func (e ephemeralServers) Find(ctx context.Context, connection, name string) (string, bool) {
	return e.c.FindDrillServer(ctx, connection, name)
}

func (e ephemeralServers) Price(ctx context.Context, connection, typ, location string) (int64, string, bool) {
	return e.c.DrillPrice(ctx, connection, typ, location)
}

func (e ephemeralServers) Connections(ctx context.Context) []recovery.CatalogEntry {
	ids, names := e.c.DrillConnections(ctx)
	out := make([]recovery.CatalogEntry, 0, len(ids))
	for i := range ids {
		out = append(out, recovery.CatalogEntry{ID: ids[i], Name: names[i]})
	}
	return out
}

// drillRestoreExecutor restores the backup chosen when the drill started
// as a Backups restore test on the drill target: into a temporary
// directory there, verified and read back, then removed. It never restores
// over or next to anything the plan names.
type drillRestoreExecutor struct{ s recoveryRunSources }

func (e drillRestoreExecutor) Start(ctx context.Context, w recovery.Work) (recovery.Outcome, error) {
	if !w.Drill || w.Server == "" {
		return recovery.Outcome{}, recovery.NotStarted(errors.New("A drill restore runs only on a drill target"))
	}
	if w.Snapshot == "" {
		return recovery.Outcome{}, recovery.NotStarted(errors.New("No backup was chosen for this restore when the drill started"))
	}
	var snapshot string
	if err := e.s.db.QueryRow(ctx, `SELECT snapshot FROM backup_snapshots WHERE id::text=$1 AND policy_id::text=$2 AND repository_id IS NOT NULL`,
		w.Snapshot, w.Step.Backup).Scan(&snapshot); err != nil {
		return recovery.Outcome{}, recovery.NotStarted(errors.New("The backup chosen when the drill started is no longer in the catalog"))
	}
	p, err := e.s.policies.PrepareRestoreTest(ctx, backuppolicies.RestoreTestRun{SnapshotID: w.Snapshot, EnvironmentID: w.Server, Trigger: "recovery-drill", Plain: !w.DrillPolicyEnv})
	if err != nil {
		return recovery.Outcome{}, recovery.NotStarted(err)
	}
	ctx = platform.WithChangeOrigin(ctx, platform.OriginManual)
	j, err := e.s.queue.Enqueue(ctx, w.User, p.Kind, p.Resource, p.Label, p.Payload)
	if err != nil {
		return recovery.Outcome{}, err
	}
	short := snapshot[:min(8, len(snapshot))]
	ref, _ := json.Marshal(restoreRef{Phase: "test", Snapshot: w.Snapshot, Job: j.ID})
	return recovery.Outcome{State: "running", Ref: string(ref), Link: jobLink(j.ID), Message: "Restore test of snapshot " + short + " on the drill target",
		Evidence: []recovery.Evidence{{Kind: "restore", Text: "Snapshot " + short + " restores into a temporary directory on the drill target, which the test removes", Link: jobLink(j.ID)}}}, nil
}

// restoreTestOf reads the restore test a drill restore's execution made.
func (s recoveryRunSources) restoreTestOf(ctx context.Context, job string) (status string, files, verified int, cleaned bool, problem string, ok bool) {
	err := s.db.QueryRow(ctx, `SELECT status,files,verified,cleaned_up,error FROM backup_restore_tests WHERE job_id::text=$1 ORDER BY started_at DESC LIMIT 1`, job).Scan(
		&status, &files, &verified, &cleaned, &problem)
	return status, files, verified, cleaned, problem, err == nil
}

func (e drillRestoreExecutor) Poll(ctx context.Context, w recovery.Work, raw string) (recovery.Outcome, error) {
	var ref restoreRef
	if err := json.Unmarshal([]byte(raw), &ref); err != nil || ref.Job == "" {
		return recovery.Outcome{State: "failed", Message: "The restore test's record is not readable"}, nil
	}
	out := e.s.follow(ctx, "job:"+ref.Job)
	out.Link = jobLink(ref.Job)
	if out.State == "running" {
		return out, nil
	}
	status, files, verified, cleaned, problem, ok := e.s.restoreTestOf(ctx, ref.Job)
	switch {
	case !ok:
		if out.State == "succeeded" {
			return recovery.Outcome{State: "failed", Message: "The execution finished without a restore test record, so nothing shows the data came back", Link: out.Link}, nil
		}
		return out, nil
	case status == "interrupted" || status != "passed" && out.State == recovery.StUnknown:
		// The drill target dropped during the test: it ran on the target
		// only, so the engine may run it again.
		msg := "The restore test was interrupted: the drill target's agent stopped answering"
		if problem != "" {
			msg += " (" + problem + ")"
		}
		out.State, out.Message = recovery.StUnknown, msg
	case status != "passed":
		msg := "The restore test did not pass"
		if problem != "" {
			msg += ": " + problem
		}
		out.State, out.Message = "failed", msg
	default:
		out.State, out.Message = "succeeded", fmt.Sprintf("The restore test passed: %d files came back and %d were verified", files, verified)
	}
	text := "The temporary directory was removed"
	if !cleaned {
		text = "The temporary directory was not removed"
	}
	out.Evidence = []recovery.Evidence{{Kind: "restore-test", Text: fmt.Sprintf("Restore test %s: %d files, %d verified. %s", status, files, verified, text), Link: out.Link}}
	return out, nil
}

func (e drillRestoreExecutor) Cancel(ctx context.Context, w recovery.Work, raw string) recovery.Stop {
	var ref restoreRef
	if json.Unmarshal([]byte(raw), &ref) != nil || ref.Job == "" {
		return recovery.Stop{Message: "the restore test's record is not readable"}
	}
	return e.s.cancelJob(ctx, w.User, "job:"+ref.Job)
}

// cleanDrill checks what a finished drill's restores left on the drill
// target. A restore test removes its own temporary directory; one still
// running is asked to stop and looked at again on the next pass.
func (s recoveryRunSources) cleanDrill(ctx context.Context, c recovery.DrillCleanup) ([]string, bool) {
	leftovers := []string{}
	done := true
	for _, st := range c.Steps {
		if st.Type != recovery.StepRestore && st.Type != recovery.StepVerify {
			continue
		}
		var ref verifyRef
		if json.Unmarshal([]byte(st.Ref), &ref) != nil || ref.Job == "" {
			leftovers = append(leftovers, st.Title+": its record is not readable, so it cannot be shown that nothing was left")
			continue
		}
		if out := s.follow(ctx, "job:"+ref.Job); out.State == "running" {
			// Even a stop that answers stopped is looked at again on the next
			// pass: only the finished restore test says whether its
			// directory was removed.
			_ = s.cancelJob(ctx, c.User, "job:"+ref.Job)
			done = false
			continue
		}
		if ref.Proxmox != "" {
			// A Proxmox backup verification removes its own temporary guest,
			// and says when it could not.
			if s.proxmox != nil {
				if _, _, _, leftover, ok := s.proxmox.VerifyOutcome(ctx, ref.Proxmox); ok && leftover {
					leftovers = append(leftovers, st.Title+": the temporary guest of the Proxmox backup verification was not removed; remove it in Proxmox")
				}
			}
			continue
		}
		if status, _, _, cleaned, _, ok := s.restoreTestOf(ctx, ref.Job); ok && !cleaned {
			if status == "interrupted" {
				leftovers = append(leftovers, st.Title+": the restore test was interrupted, so its temporary directory on the drill target may remain; the agent removes it when it starts again")
			} else {
				leftovers = append(leftovers, st.Title+": the restore test's temporary directory on the drill target was not removed")
			}
		}
	}
	return leftovers, done
}
