package actions

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Device policies (docs/DEVICES.md) follow and start an Action placed on
// Server hosts. A run they start always waits for its Approval: only a
// Schedule may use Run Without Approval.

// DeviceRun is how a script last went on one Server.
type DeviceRun struct {
	Status, Reason string
	At             time.Time
	// Rejected is whether somebody refused to approve this version of the
	// script there: it is then not asked for again by itself.
	Rejected bool
}

// DeviceScript is an Action placed on Server hosts, with the last run of
// its deployed version by Server.
func (m *Module) DeviceScript(ctx context.Context, id string) (name string, version int, runs map[string]DeviceRun, err error) {
	var settings Settings
	var runtime string
	if err = m.DB.QueryRow(ctx, `SELECT name,runtime,settings,version FROM actions WHERE id::text=$1`, id).Scan(&name, &runtime, &settings, &version); err != nil {
		return "", 0, nil, errors.New("The Action no longer exists")
	}
	if !onHosts(runtime, settings) {
		return "", 0, nil, errors.New("Choose an Action that runs on Server hosts")
	}
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT ON (t.environment_id) t.environment_id::text,CASE WHEN r.state='waiting' THEN 'waiting' ELSE t.status END,
 CASE WHEN r.state='waiting' THEN 'Its run waits for approval' ELSE t.reason END,COALESCE(t.finished_at,r.created_at),
 EXISTS(SELECT 1 FROM action_host_targets o JOIN action_host_runs x ON x.id=o.run_id WHERE x.action_id=r.action_id AND x.version=r.version AND NOT x.test AND x.state='rejected' AND o.environment_id=t.environment_id AND o.reason=$3)
 FROM action_host_targets t JOIN action_host_runs r ON r.id=t.run_id WHERE r.action_id::text=$1 AND r.version=$2 AND NOT r.test AND r.state<>'rejected' ORDER BY t.environment_id,r.created_at DESC`, id, version, reasonNotApproved)
	if err != nil {
		return "", 0, nil, err
	}
	defer rows.Close()
	runs = map[string]DeviceRun{}
	for rows.Next() {
		var server string
		var x DeviceRun
		if err = rows.Scan(&server, &x.Status, &x.Reason, &x.At, &x.Rejected); err != nil {
			return "", 0, nil, err
		}
		runs[server] = x
	}
	return name, version, runs, rows.Err()
}

// DropServer takes a Server that became a personal device out of the runs
// that wait for it, and ends the runs that have nobody left.
func (m *Module) DropServer(ctx context.Context, server string) error {
	if _, err := m.DB.Exec(ctx, `UPDATE action_host_targets t SET status='cancelled',reason=$2,finished_at=now() FROM action_host_runs r
 WHERE r.id=t.run_id AND t.environment_id::text=$1 AND t.status IN ('pending','waiting') AND r.state IN ('waiting','queued','running')`, server, reasonPersonal); err != nil {
		return err
	}
	rows, err := m.DB.Query(ctx, `UPDATE action_host_runs r SET state='cancelled',error='It ran only on a device that became personal',finished_at=now()
 WHERE r.state='waiting' AND EXISTS(SELECT 1 FROM action_host_targets t WHERE t.run_id=r.id AND t.environment_id::text=$1)
 AND NOT EXISTS(SELECT 1 FROM action_host_targets t WHERE t.run_id=r.id AND t.status='pending') RETURNING r.id::text`, server)
	if err != nil {
		return err
	}
	ended, err := pgx.CollectRows(rows, pgx.RowTo[string])
	for _, id := range ended {
		m.closeHostApproval(ctx, id)
	}
	return err
}

// RunOnDevices starts the deployed version of an Action on these Servers
// instead of the ones it is placed on, as u, who has to manage them all.
func (m *Module) RunOnDevices(ctx context.Context, u platform.User, id string, servers []string) (string, error) {
	var name, runtime, script, workspaceID string
	var version int
	var settings Settings
	var defaults []byte
	var schema *Schema
	if err := m.DB.QueryRow(ctx, `SELECT name,runtime,settings,script,arguments,schema,version,workspace_id FROM actions WHERE id::text=$1`, id).
		Scan(&name, &runtime, &settings, &script, &defaults, &schema, &version, &workspaceID); err != nil {
		return "", errors.New("The Action no longer exists")
	}
	if !onHosts(runtime, settings) || settings.Host == nil {
		return "", errors.New("Choose an Action that runs on Server hosts")
	}
	if len(servers) == 0 {
		return "", errors.New("Choose the devices it runs on")
	}
	script, err := m.Vault.Open(script)
	if err != nil {
		return "", errors.New("The Action's script could not be opened")
	}
	host := *settings.Host
	host.Targets = HostTargets{Servers: slices.Clone(servers)}
	settings.Host = &host
	var d map[string]any
	_ = json.Unmarshal(defaults, &d)
	p, err := runPayload(id, name, runtime, settings, script, d, schema, nil)
	if err != nil {
		return "", err
	}
	p.Version = version
	s, err := m.prepareHost(ctx, u, p, workspaceID, "automation")
	if err != nil {
		return "", err
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return "", errors.New("Action storage unavailable")
	}
	defer tx.Rollback(ctx)
	run, _, err := m.beginHost(ctx, tx, u, s)
	if err != nil {
		return "", err
	}
	if err = platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: u.Username, ActorID: u.ID, Action: "action.host.start", Resource: run, Outcome: "success",
		Details: map[string]any{"action": id, "actionName": name, "version": version, "servers": len(s.Run), "source": "device policy"}}); err != nil {
		return "", err
	}
	if err = tx.Commit(ctx); err != nil {
		return "", errors.New("Could not start the run")
	}
	return run, m.afterHostBegin(ctx, u, run, s)
}
