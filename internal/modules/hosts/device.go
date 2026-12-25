package hosts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// DevicePatch asks for a server's updates now, for a patch run of the
// Devices module (docs/DEVICES.md).
type DevicePatch struct {
	SecurityOnly bool
	Reboot       string
	ProcedureID  string
	Reason       string
	// Windowed says that the patch run has maintenance windows of its own,
	// or a reason not to wait for one, so this module's do not hold it up.
	Windowed bool
}

// DevicePatched is the package run it started, or UpToDate.
type DevicePatched struct {
	Run      string
	UpToDate bool
	Packages int
	Message  string
}

// ErrLater is a server that cannot be updated now but may be soon.
type ErrLater struct{ Reason string }

func (e *ErrLater) Error() string { return e.Reason }

// PatchDevice checks a server's updates, plans what the check found and
// queues it, as an administrator would by hand: the same plan, backup gate,
// change calendar, restart and verification.
func (m *Module) PatchDevice(ctx context.Context, u platform.User, id string, in DevicePatch) (DevicePatched, error) {
	none := DevicePatched{}
	env, _, err := m.Environments.Get(ctx, id)
	if err != nil {
		return none, errors.New("Environment unavailable")
	}
	agent, ok := agentID(env)
	if !ok {
		return none, errors.New(unavailable)
	}
	if on, err := m.enabled(ctx, env.ID); err != nil || !on {
		return none, errors.New("Host management is disabled for this environment")
	}
	if m.OSCheck == nil || m.OSUpdate == nil || m.Jobs == nil {
		return none, errors.New("Package updates are unavailable")
	}
	var active bool
	if err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM host_package_runs WHERE environment_id::text=$1 AND status IN ('scheduled','queued','running'))`, env.ID).Scan(&active); err != nil {
		return none, errors.New("Its package updates could not be read")
	}
	if active {
		return none, &ErrLater{"Another package update of it is scheduled or running"}
	}
	s, err := m.packageSettings(ctx)
	if err != nil {
		return none, errors.New("Could not load package update settings")
	}
	if s.RequireWindow && !s.Open && !in.Windowed {
		return none, &ErrLater{"Package updates run in maintenance windows"}
	}
	check, err := m.check(ctx, env.ID, agent)
	if err != nil {
		return none, errors.New("Its updates could not be checked: " + err.Error())
	}
	// The time kept with the check, as the plan of a person names it.
	_, at, err := m.latestCheck(ctx, env.ID)
	if err != nil {
		return none, errors.New("Its updates could not be read")
	}
	p := PackagePlan{ID: platform.ID(), EnvironmentID: env.ID, Family: check.Family, Manager: check.Manager, CheckedAt: at, Reboot: in.Reboot, ProcedureID: in.ProcedureID,
		CreatedBy: u.Username, CreatedAt: m.now(), Packages: []agentprotocol.PendingUpdate{}}
	for _, x := range check.Updates {
		if !in.SecurityOnly || x.Security {
			p.Packages = append(p.Packages, x)
		}
	}
	if len(p.Packages) == 0 {
		return DevicePatched{UpToDate: true}, nil
	}
	out := DevicePatched{Run: platform.ID()}
	if n := len(p.Packages); n > 500 {
		p.Packages = p.Packages[:500]
		out.Message = fmt.Sprintf("500 of its %d updates", n)
	}
	out.Packages = len(p.Packages)
	if commands(p) == nil {
		return none, errors.New("Upgrading packages on " + firstNonEmpty(check.Distribution, "this system") + " is not supported")
	}
	p.Digest = planDigest(p)
	packages, _ := json.Marshal(p.Packages)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return none, errors.New("Could not save the plan")
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `INSERT INTO host_package_plans(id,environment_id,packages,family,manager,checked_at,reboot,procedure_id,digest,created_by,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		p.ID, p.EnvironmentID, packages, p.Family, p.Manager, p.CheckedAt, p.Reboot, p.ProcedureID, p.Digest, p.CreatedBy, p.CreatedAt); err != nil {
		return none, errors.New("Could not save the plan")
	}
	// Scheduled first: a change freeze then only moves its time, and one
	// cut off here is picked up by the schedule.
	if _, err = tx.Exec(ctx, `INSERT INTO host_package_runs(id,plan_id,environment_id,status,requested_by,requested_by_id,override,scheduled_for,created_at) VALUES($1,$2,$3,'scheduled',$4,$5,$6,$7,$8)`,
		out.Run, p.ID, p.EnvironmentID, u.Username, u.ID, in.Reason, m.now().Add(10*time.Minute), m.now()); err != nil {
		return none, errors.New("Could not start the run")
	}
	if err = platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: u.Username, ActorID: u.ID, Action: "host.packages.run", Resource: out.Run, Outcome: "success",
		Details: map[string]any{"server": env.ID, "packages": len(p.Packages), "reason": in.Reason}}); err != nil {
		return none, errors.New("Could not record the run")
	}
	if err = tx.Commit(ctx); err != nil {
		return none, errors.New("Could not start the run")
	}
	if _, err = m.enqueue(ctx, u, out.Run, env.ID); err != nil {
		if deferral, _, frozen := platform.FrozenChange(err); frozen && deferral != "" && deferral != "skip" {
			return out, nil
		}
		return none, err
	}
	return out, nil
}

// DropServer cancels the package updates that wait for a server that became
// a personal device.
func (m *Module) DropServer(ctx context.Context, server string) error {
	_, err := m.DB.Exec(ctx, `UPDATE host_package_runs SET status='cancelled',finished_at=$2,message='The server became a personal device' WHERE environment_id::text=$1 AND status IN ('scheduled','queued')`, server, m.now())
	return err
}

// PatchState is how a package run stands: scheduled, queued, running,
// succeeded, failed or cancelled, with its message.
func (m *Module) PatchState(ctx context.Context, run string) (status, message string, err error) {
	err = m.DB.QueryRow(ctx, `SELECT status,message FROM host_package_runs WHERE id::text=$1`, run).Scan(&status, &message)
	return status, message, err
}
