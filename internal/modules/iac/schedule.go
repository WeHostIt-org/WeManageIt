package iac

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Scheduled plans: an environment plans (or, for Ansible, checks) its
// branch every so many hours, acting as the person who set the schedule.
// A schedule never applies anything. When that person may no longer start
// plans of the project or run on its runner, the schedule pauses with the
// reason until someone who may sets it again. Each tick starts at most one
// scheduled run per project and a few per tenant.

// schedule is what saving an environment does to its schedule.
type schedule struct {
	ownerID, owner string
	next           *time.Time
	// renewed replaces the schedule's note with note (empty: none).
	renewed bool
	note    string
}

// Bounds of scheduled runs.
const (
	scheduledPerTick   = 50
	scheduledPerTenant = 5
)

// scheduleFor decides an environment's schedule as it is saved: off, kept
// as it was, or set by the caller, who must be allowed to start plans of
// the project and run on its runner. When someone other than its owner
// changes where or on what the schedule runs (the runner, network,
// Credential, Servers, tags or logins), the caller takes it over if they
// may; otherwise it pauses until someone who may sets it again.
func (m *Module) scheduleFor(ctx context.Context, p Project, before Environment, in EnvironmentInput) (schedule, error) {
	if in.ScheduleHours == 0 {
		return schedule{renewed: true}, nil
	}
	u := caller(ctx)
	if in.ScheduleHours == before.ScheduleHours && before.ScheduleNote == "" && before.scheduleOwnerID != "" && before.ScheduleNext != nil {
		kept := schedule{ownerID: before.scheduleOwnerID, owner: before.ScheduleOwner, next: before.ScheduleNext}
		if u.ID == before.scheduleOwnerID || !scheduleTargetChanged(before, in) {
			return kept, nil
		}
		if s, err := m.takeSchedule(ctx, p, u, in.RunnerKind, in.RunnerID, in.ScheduleHours); err == nil {
			return s, nil
		}
		kept.next, kept.renewed = nil, true
		kept.note = clip("Paused: "+u.Username+" changed where or on what it runs. Someone who may plan this project sets the schedule again.", 300)
		return kept, nil
	}
	return m.takeSchedule(ctx, p, u, in.RunnerKind, in.RunnerID, in.ScheduleHours)
}

// scheduleTargetChanged reports a change to where or on what an
// environment's scheduled runs run.
func scheduleTargetChanged(before Environment, in EnvironmentInput) bool {
	return before.RunnerKind != in.RunnerKind || before.RunnerID != in.RunnerID || before.Network != in.Network || before.ProxyURL != in.ProxyURL ||
		before.CredentialID != in.CredentialID || hostsChanged(before, in)
}

// takeSchedule makes u the owner of a schedule, when u may plan the
// project and run on the runner.
func (m *Module) takeSchedule(ctx context.Context, p Project, u platform.User, runnerKind, runnerID string, hours int) (schedule, error) {
	if _, err := m.mayPlan(ctx, u.ID, p); err != nil {
		return schedule{}, errors.New("Only someone who may start plans of this project sets its schedule")
	}
	if err := m.mayRunOn(ctx, u, runnerKind, runnerID); err != nil {
		return schedule{}, err
	}
	next := m.scheduleNow().Add(time.Duration(hours) * time.Hour)
	return schedule{ownerID: u.ID, owner: u.Username, next: &next, renewed: true}, nil
}

// projectChanged pauses, or hands to the caller, the schedules of a
// project's environments set by someone else, after the caller changed
// what the project runs (its repository, folder, image or playbook).
func (m *Module) projectChanged(ctx context.Context, tx pgx.Tx, p Project) error {
	u := caller(ctx)
	for _, e := range p.Environments {
		if e.ScheduleHours == 0 || e.scheduleOwnerID == "" || e.scheduleOwnerID == u.ID || e.ScheduleNext == nil {
			continue
		}
		if s, err := m.takeSchedule(ctx, p, u, e.RunnerKind, e.RunnerID, e.ScheduleHours); err == nil {
			if _, err = tx.Exec(ctx, `UPDATE iac_environments SET schedule_owner_id=$2,schedule_owner=$3 WHERE id=$1`, e.ID, s.ownerID, s.owner); err != nil {
				return err
			}
			continue
		}
		if _, err := tx.Exec(ctx, `UPDATE iac_environments SET schedule_next=NULL,schedule_note=$2 WHERE id=$1`, e.ID,
			clip("Paused: "+u.Username+" changed what the project runs. Someone who may plan this project sets the schedule again.", 300)); err != nil {
			return err
		}
	}
	return nil
}

// runSchedules starts the scheduled runs that are due, across tenants.
func (m *Module) runSchedules(ctx context.Context) {
	rows, err := m.DB.Query(ctx, `SELECT e.id::text,e.tenant_id FROM iac_environments e WHERE e.schedule_hours>0 AND e.schedule_next IS NOT NULL AND e.schedule_next<=$1
 ORDER BY e.schedule_next LIMIT `+itoa(scheduledPerTick), m.scheduleNow())
	if err != nil {
		return
	}
	type due struct {
		id     string
		tenant int64
	}
	var list []due
	for rows.Next() {
		var d due
		if rows.Scan(&d.id, &d.tenant) == nil {
			list = append(list, d)
		}
	}
	rows.Close()
	started := map[int64]int{}
	projects := map[string]bool{}
	for _, d := range list {
		// An archived tenant's scheduled runs do not start (stage 8).
		if started[d.tenant] >= scheduledPerTenant || platform.TenantArchived(ctx, m.DB, tenant.ID(d.tenant)) {
			continue
		}
		tctx := tenant.With(ctx, tenant.ID(d.tenant))
		project, ok := m.scheduled(tctx, d.id, projects)
		if project != "" {
			projects[project] = true
		}
		if ok {
			started[d.tenant]++
		}
	}
}

// scheduled starts one environment's scheduled run, or pauses its
// schedule with the reason it cannot run. It reports the project and
// whether a run was queued.
func (m *Module) scheduled(ctx context.Context, envID string, busy map[string]bool) (string, bool) {
	e, err := scanEnvironment(m.DB.QueryRow(ctx, `SELECT `+environmentColumns+` FROM iac_environments e WHERE e.id=$1 AND e.tenant_id=$2`, envID, tenantArg(ctx)))
	if err != nil {
		return "", false
	}
	p, err := scanProject(m.DB.QueryRow(ctx, `SELECT `+projectColumns+m.projectFrom(ctx)+` WHERE p.id=$1 AND p.tenant_id=$2`, e.ProjectID, tenantArg(ctx)))
	if err != nil {
		return "", false
	}
	if busy[p.ID] {
		return p.ID, false
	}
	// A project already running or waiting waits for the next tick.
	var open bool
	if m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM iac_runs WHERE project_id=$1 AND state IN ('queued','running'))`, p.ID).Scan(&open) != nil || open {
		return p.ID, false
	}
	pause := func(why string) {
		_, _ = m.DB.Exec(ctx, `UPDATE iac_environments SET schedule_next=NULL,schedule_note=$2 WHERE id=$1`, e.ID, clip(why, 300))
	}
	actor, err := m.mayPlan(ctx, e.scheduleOwnerID, p)
	if err != nil {
		pause("Paused: " + err.Error() + ". Someone who may plan this project sets the schedule again.")
		return p.ID, false
	}
	if err = m.mayRunOn(ctx, actor, e.RunnerKind, e.RunnerID); err != nil {
		pause("Paused: " + err.Error() + ".")
		return p.ID, false
	}
	next := m.scheduleNow().Add(time.Duration(e.ScheduleHours) * time.Hour)
	tag, err := m.DB.Exec(ctx, `UPDATE iac_environments SET schedule_next=$2,schedule_note='' WHERE id=$1 AND schedule_next IS NOT NULL AND schedule_next<=$3`, e.ID, next, m.scheduleNow())
	if err != nil || tag.RowsAffected() == 0 {
		return p.ID, false
	}
	// The run acts as the person who set the schedule, with the plan right
	// they hold (raised for the queue, as an approved apply is).
	qctx := ctx
	if actor.Role != "admin" {
		qctx = platform.WithDelegation(qctx, platform.Delegation{Grant: "right:iac.plan", Role: actor.Role})
		actor.Role = "admin"
	}
	qctx = platform.WithUser(qctx, actor)
	if _, _, err = m.queue(qctx, actor, p, e, trigger{Kind: "schedule"}); err != nil {
		_, _ = m.DB.Exec(ctx, `UPDATE iac_environments SET schedule_note=$2 WHERE id=$1`, e.ID, clip(fmt.Sprintf("The last scheduled run could not start: %s", err), 300))
		return p.ID, false
	}
	return p.ID, true
}
