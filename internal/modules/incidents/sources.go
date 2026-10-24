package incidents

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// Execution failures and vulnerability findings are swept rather than
// pushed: every 30 seconds, while an enabled rule of that source exists,
// root runs of Actions and Flows that failed, and findings that opened,
// after the rule last changed (so turning a rule on does not open
// incidents for old history), within the last hour. Each is claimed once
// in incident_source_seen, so several Cores never queue it twice.

var sweepMu sync.Mutex
var lastSweep time.Time

func (m *Module) sweepSources(ctx context.Context) {
	sweepMu.Lock()
	if m.now().Sub(lastSweep) < 30*time.Second {
		sweepMu.Unlock()
		return
	}
	lastSweep = m.now()
	sweepMu.Unlock()
	m.SweepSources(ctx)
}

// SweepSources queues new execution failures and findings for the rules.
func (m *Module) SweepSources(ctx context.Context) {
	var execSince, vulnSince *time.Time
	_ = m.DB.QueryRow(ctx, `SELECT min(updated_at) FILTER (WHERE source='execution'),min(updated_at) FILTER (WHERE source='vulnerability') FROM incident_rules WHERE enabled`).Scan(&execSince, &vulnSince)
	if execSince != nil {
		m.claim(ctx, "execution", `SELECT j.id::text FROM jobs j JOIN action_results r ON r.job_id=j.id JOIN actions a ON a.id=r.action_id
 WHERE j.state='failed' AND j.parent_id IS NULL AND NOT r.test AND j.finished_at>GREATEST($1,now()-interval '1 hour')
 UNION ALL SELECT j.id::text FROM jobs j JOIN flow_runs r ON r.job_id=j.id JOIN flows f ON f.id=r.flow_id
 WHERE j.state='failed' AND j.parent_id IS NULL AND NOT r.test AND j.finished_at>GREATEST($1,now()-interval '1 hour') LIMIT 200`, *execSince)
	}
	if vulnSince != nil {
		m.claim(ctx, "vulnerability", `SELECT id::text FROM vuln_findings WHERE resolved_at IS NULL AND NOT disputed AND exception_id IS NULL AND workflow<>'accepted'
 AND first_seen>GREATEST($1,now()-interval '1 hour') LIMIT 200`, *vulnSince)
	}
}

func (m *Module) claim(ctx context.Context, kind, sql string, since time.Time) {
	rows, err := m.DB.Query(ctx, sql, since)
	if err != nil {
		return
	}
	refs := []string{}
	for rows.Next() {
		var ref string
		if rows.Scan(&ref) == nil {
			refs = append(refs, ref)
		}
	}
	rows.Close()
	for _, ref := range refs {
		_ = m.tx(ctx, func(tx pgx.Tx) error {
			tag, err := tx.Exec(ctx, `INSERT INTO incident_source_seen(kind,ref) VALUES($1,$2) ON CONFLICT DO NOTHING`, kind, ref)
			if err != nil || tag.RowsAffected() == 0 {
				return err
			}
			_, err = tx.Exec(ctx, `INSERT INTO incident_signal_queue(kind,ref,event) VALUES($1,$2,'fail')`, kind, ref)
			return err
		})
	}
	if len(refs) > 0 {
		m.signal()
	}
}

// executionSignal describes a failed run of an Action or Flow.
func (m *Module) executionSignal(ctx context.Context, tx pgx.Tx, job string) (Signal, error) {
	s := Signal{Source: "execution", JobID: job, Level: "warning", Details: map[string]string{}}
	var kind, item, name, workspace, workspaceName, actor, folder string
	var tags []string
	err := tx.QueryRow(ctx, `SELECT 'action',a.id::text,a.name,w.id::text,w.name,j.actor,COALESCE(fo.name,''),COALESCE((SELECT array_agg(t) FROM unnest(COALESCE(rm.tags,'{}'::text[])) t),'{}')
 FROM jobs j JOIN action_results r ON r.job_id=j.id JOIN actions a ON a.id=r.action_id JOIN workspaces w ON w.id=a.workspace_id
 LEFT JOIN workspace_folders fo ON fo.id=a.folder_id LEFT JOIN resource_metadata rm ON rm.kind='action' AND rm.id=a.id::text WHERE j.id::text=$1
 UNION ALL SELECT 'flow',f.id::text,f.name,w.id::text,w.name,j.actor,COALESCE(fo.name,''),COALESCE((SELECT array_agg(t) FROM unnest(COALESCE(rm.tags,'{}'::text[])) t),'{}')
 FROM jobs j JOIN flow_runs r ON r.job_id=j.id JOIN flows f ON f.id=r.flow_id JOIN workspaces w ON w.id=f.workspace_id
 LEFT JOIN workspace_folders fo ON fo.id=f.folder_id LEFT JOIN resource_metadata rm ON rm.kind='flow' AND rm.id=f.id::text WHERE j.id::text=$1 LIMIT 1`, job).
		Scan(&kind, &item, &name, &workspace, &workspaceName, &actor, &folder, &tags)
	if err == pgx.ErrNoRows {
		return Signal{}, nil
	}
	if err != nil {
		return Signal{}, err
	}
	s.Type, s.Key = kind, kind+":"+item
	s.Title = fmt.Sprintf("%s %s failed", strings.ToUpper(kind[:1])+kind[1:], name)
	s.Message = "Run " + job + " failed in workspace " + workspaceName
	s.Workspace, s.Item, s.Folder, s.ItemTags = workspace, item, folder, tags
	s.Details = map[string]string{"job": job, "workspace": workspaceName, "startedBy": actor}
	s.Resources = []Resource{{Kind: "workspace_item", ID: kind + ":" + item, Name: name}}
	return s, nil
}

// findingSignal describes a vulnerability finding.
func (m *Module) findingSignal(ctx context.Context, tx pgx.Tx, id string) (Signal, error) {
	s := Signal{Source: "vulnerability", FindingID: id, Details: map[string]string{}}
	var advisory, pkg, installed, severity, title, fix string
	var score float32
	err := tx.QueryRow(ctx, `SELECT advisory,package,installed,severity,title,score,kev,fix_state FROM vuln_findings WHERE id::text=$1 AND resolved_at IS NULL`, id).
		Scan(&advisory, &pkg, &installed, &severity, &title, &score, &s.Kev, &fix)
	if err == pgx.ErrNoRows {
		return Signal{}, nil
	}
	if err != nil {
		return Signal{}, err
	}
	s.Type, s.Cvss, s.Fix = "vulnerability", float64(score), fix == "available"
	s.Level = map[string]string{"critical": "critical", "high": "warning"}[strings.ToLower(severity)]
	if s.Level == "" {
		s.Level = "info"
	}
	s.Key = advisory + ":" + pkg
	s.Title = fmt.Sprintf("%s in %s %s", advisory, pkg, installed)
	s.Message = title
	s.Details = map[string]string{"advisory": advisory, "package": pkg, "installed": installed, "severity": severity}
	rows, err := tx.Query(ctx, `SELECT DISTINCT e.id::text,e.name FROM vuln_findings f JOIN vuln_links l ON l.artifact_id=f.artifact_id JOIN environments e ON e.id=l.environment_id WHERE f.id::text=$1 LIMIT 20`, id)
	if err != nil {
		return s, err
	}
	for rows.Next() {
		var env, name string
		if rows.Scan(&env, &name) == nil {
			s.Resources = append(s.Resources, Resource{Kind: "server", ID: env, Name: name, EnvironmentID: env})
		}
	}
	rows.Close()
	m.resolveAssets(ctx, &s)
	return s, nil
}
