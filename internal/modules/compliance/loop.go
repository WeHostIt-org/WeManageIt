package compliance

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/modules/jobs"
)

// defaultAssignments are created once, when the module is first set up:
// read-only scans of every server, container, cluster and endpoint, daily.
var defaultAssignments = []string{"linux-l1", "docker-host", "docker-containers", "kubernetes-api", "tls-endpoints", "windows-l1"}

func (m *Module) seedAssignments(ctx context.Context) error {
	var seeded bool
	if err := m.DB.QueryRow(ctx, `SELECT COALESCE((settings->>'seeded')::boolean,false) FROM compliance_settings`).Scan(&seeded); err != nil {
		return err
	}
	if seeded {
		// Installations from before Windows was managed get its baseline too,
		// once.
		_, err := m.DB.Exec(ctx, `WITH s AS (UPDATE compliance_settings SET settings=settings||'{"seededWindows":true}' WHERE settings->>'seededWindows' IS NULL RETURNING 1)
 INSERT INTO compliance_assignments(id,benchmark_id,schedule,updated_by) SELECT gen_random_uuid(),'windows-l1','daily','system' FROM s WHERE NOT EXISTS(SELECT 1 FROM compliance_assignments WHERE benchmark_id='windows-l1')`)
		return err
	}
	for _, b := range defaultAssignments {
		if _, err := m.DB.Exec(ctx, `INSERT INTO compliance_assignments(id,benchmark_id,schedule,updated_by) VALUES(gen_random_uuid(),$1,'daily','system')`, b); err != nil {
			return err
		}
	}
	_, err := m.DB.Exec(ctx, `UPDATE compliance_settings SET settings=settings||'{"seeded":true,"seededWindows":true}'`)
	return err
}

// due coalesces assets whose configuration changed (deploys, updates)
// until the loop scans them.
type dueSet struct {
	mu    sync.Mutex
	items map[string]time.Time
}

var due = dueSet{items: map[string]time.Time{}}

// MarkDue asks for an asset to be scanned and checked for drift soon
// (within about five minutes, coalesced).
func (m *Module) MarkDue(asset string) {
	due.mu.Lock()
	if _, ok := due.items[asset]; !ok {
		due.items[asset] = time.Now()
	}
	due.mu.Unlock()
	m.Signal()
}

// JobFinished marks what a finished execution changed as due: deploys,
// container changes and host updates.
func (m *Module) JobFinished(kind, resource, state string) {
	if state != "succeeded" {
		return
	}
	switch {
	case strings.HasPrefix(kind, "stack."):
		if id, ok := strings.CutPrefix(resource, "stack:"); ok {
			m.MarkDue(StackKey(id))
		}
	case strings.HasPrefix(kind, "host.") || kind == "vulnerability.remediate":
		if env, ok := strings.CutPrefix(resource, "environment:"); ok {
			m.MarkDue(ServerKey(env))
		}
	}
}

// StackJobEnded follows a Stack's Compose execution (the jobs queue names
// it by its compose: resource, which the caller resolves to the Stack). A
// successful deploy checks the Stack for drift at once, so Deploy From Git
// clears what it fixed without waiting for the drift interval; start, stop,
// restart and down mark it due as other changes do.
func (m *Module) StackJobEnded(ctx context.Context, stackID, kind, state string) {
	if state != "succeeded" || stackID == "" {
		return
	}
	asset := StackKey(stackID)
	switch kind {
	case "compose.deploy":
		u, err := m.actor(ctx)
		if err != nil {
			return
		}
		if _, err := m.Jobs.Enqueue(ctx, u, "compliance.drift", "compliance-drift:"+asset+":", "Check the Stack for configuration drift after a deploy", DriftRequest{Asset: asset}); err != nil {
			// A check of this Stack already queued or running: check it
			// again soon, after that one.
			m.MarkDue(asset)
		}
		var env string
		if m.DB.QueryRow(ctx, `SELECT environment_id::text FROM stacks WHERE id::text=$1`, stackID).Scan(&env) == nil {
			_ = m.queueDeploy(ctx, u, env)
		}
	case "compose.start", "compose.stop", "compose.restart", "compose.down":
		m.MarkDue(asset)
	}
}

// Start runs the background work on the leader replica until ctx ends;
// it returns at once, as the other leader loops do.
func (m *Module) Start(ctx context.Context) {
	if err := m.seedAssignments(ctx); err != nil {
		slog.ErrorContext(ctx, "Compliance: seeding assignments failed", "error", err)
	}
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		m.tick(ctx)
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			case <-m.wake:
			}
			m.tick(ctx)
		}
	}()
}

var last = struct {
	sync.Mutex
	drift, evaluate, deploy, snapshot, retention time.Time
}{}

func (m *Module) tick(ctx context.Context) {
	u, err := m.actor(ctx)
	if err != nil {
		return
	}
	s, err := m.Settings(ctx)
	if err != nil {
		return
	}
	now := m.now()
	m.expireWaivers(ctx)
	m.expireApprovals(ctx)
	// Scheduled assignments.
	assignments, err := m.loadAssignments(ctx)
	if err == nil {
		for _, a := range assignments {
			if !a.Enabled || a.Schedule == "manual" {
				continue
			}
			every := map[string]time.Duration{"hourly": time.Hour, "daily": time.Duration(s.ScanHours) * time.Hour, "weekly": 7 * 24 * time.Hour}[a.Schedule]
			if b, err := m.benchmark(ctx, a.Benchmark); err == nil && b.Asset == "endpoint" && a.Schedule == "daily" {
				every = time.Duration(s.TLSHours) * time.Hour
			}
			if a.LastRun != nil && now.Sub(*a.LastRun) < every {
				continue
			}
			if _, err := m.Jobs.Enqueue(ctx, u, "compliance.scan", "compliance-scan:"+a.ID, "Scheduled compliance scan", ScanRequest{Assignment: a.ID}); errors.As(err, new(*jobs.StoppedError)) {
				// A kill switch is on: the scan stays due.
				continue
			} else if err != nil && !errors.Is(err, jobs.ErrBusy) {
				slog.ErrorContext(ctx, "Compliance: scheduling failed", "assignment_id", a.ID, "error", err)
				continue
			}
			_, _ = m.DB.Exec(ctx, `UPDATE compliance_assignments SET last_run=now() WHERE id::text=$1`, a.ID)
		}
	}
	// Changed assets, five minutes after the change.
	due.mu.Lock()
	ready := []string{}
	for asset, at := range due.items {
		if now.Sub(at) >= 5*time.Minute {
			ready = append(ready, asset)
			delete(due.items, asset)
		}
	}
	due.mu.Unlock()
	for _, asset := range ready {
		if strings.HasPrefix(asset, "stack:") {
			_, _ = m.Jobs.Enqueue(ctx, u, "compliance.drift", "compliance-drift:"+asset+":", "Check for configuration drift", DriftRequest{Asset: asset})
			_, _ = m.Jobs.Enqueue(ctx, u, "compliance.evaluate", "compliance-evaluate", "Evaluate compliance policies", struct{ Subjects []string }{[]string{"compose", "asset"}})
			continue
		}
		_, _ = m.Jobs.Enqueue(ctx, u, "compliance.scan", "compliance-scan:"+asset, "Compliance scan after a change", ScanRequest{Asset: asset})
	}
	last.Lock()
	defer last.Unlock()
	if now.Sub(last.drift) >= time.Duration(s.DriftMinutes)*time.Minute {
		if _, err := m.Jobs.Enqueue(ctx, u, "compliance.drift", "compliance-drift::", "Check for configuration drift", DriftRequest{}); err == nil || errors.Is(err, jobs.ErrBusy) {
			last.drift = now
		}
	}
	if now.Sub(last.evaluate) >= 6*time.Hour {
		if _, err := m.Jobs.Enqueue(ctx, u, "compliance.evaluate", "compliance-evaluate", "Evaluate compliance policies", struct{ Subjects []string }{}); err == nil || errors.Is(err, jobs.ErrBusy) {
			last.evaluate = now
		}
	}
	if now.Sub(last.deploy) >= 6*time.Hour {
		if err := m.queueDeploy(ctx, u, ""); err == nil || errors.Is(err, jobs.ErrBusy) {
			last.deploy = now
		}
	}
	if now.Sub(last.snapshot) >= time.Hour {
		if err := m.snapshot(ctx); err == nil {
			last.snapshot = now
		} else {
			slog.ErrorContext(ctx, "Compliance: scores snapshot failed", "error", err)
		}
	}
	if now.Sub(last.retention) >= 24*time.Hour {
		m.retain(ctx, s)
		last.retention = now
	}
}

// expireApprovals: an approval that expired or was cancelled returns its
// plan to draft and rejects its waiver or held change.
func (m *Module) expireApprovals(ctx context.Context) {
	_, _ = m.DB.Exec(ctx, `UPDATE compliance_plans p SET status='draft',approval_id=NULL FROM approvals a WHERE p.approval_id=a.id AND p.status='pending'
 AND (a.state='cancelled' OR a.state='waiting' AND a.expires_at<now())`)
	_, _ = m.DB.Exec(ctx, `UPDATE compliance_waivers w SET status='rejected',decided_by='expired',decided_at=now() FROM approvals a WHERE w.approval_id=a.id AND w.status='pending'
 AND (a.state='cancelled' OR a.state='waiting' AND a.expires_at<now())`)
	_, _ = m.DB.Exec(ctx, `UPDATE compliance_admissions c SET outcome='blocked' FROM approvals a WHERE c.approval_id=a.id AND c.outcome='approval'
 AND (a.state='cancelled' OR a.state='waiting' AND a.expires_at<now())`)
}

// retain deletes old results, admissions and scores.
func (m *Module) retain(ctx context.Context, s Settings) {
	now := m.now()
	for _, q := range []struct {
		days int
		sql  string
	}{
		{s.ResultDays, `DELETE FROM compliance_scans WHERE started_at<$1 AND id NOT IN (SELECT DISTINCT ON (asset,benchmark_id) id FROM compliance_scans ORDER BY asset,benchmark_id,started_at DESC)`},
		{s.AdmissionDays, `DELETE FROM compliance_admissions WHERE at<$1 AND outcome<>'approval'`},
		{s.ScoreDays, `DELETE FROM compliance_scores WHERE day<$1`},
		// Resolved findings and drift stay as long as scores, so reports of
		// past periods keep their evidence.
		{s.ScoreDays, `DELETE FROM compliance_drift WHERE resolved_at<$1`},
		{s.ScoreDays, `DELETE FROM compliance_findings WHERE state='resolved' AND resolved_at<$1`},
	} {
		if _, err := m.DB.Exec(ctx, q.sql, now.AddDate(0, 0, -q.days)); err != nil {
			slog.ErrorContext(ctx, "Compliance retention failed", "error", err)
		}
	}
}
