package vulnerabilities

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// imageJobs change what images a server has.
var imageJobs = []string{"image.pull", "build.run", "container.create", "container.replace", "git.deploy", "workload.move", "updates.check", "gitops.apply", "import.apply"}

// Finished is called when an execution ends; executions that may add
// images make the watcher check servers at once.
func (m *Module) Finished(kind, state string) {
	if state == "succeeded" && (slices.Contains(imageJobs, kind) || strings.HasPrefix(kind, "compose.")) {
		m.Wake()
	}
}

// Wake asks the watcher to check now.
func (m *Module) Wake() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// Run refreshes the advisory database when it is due and scans servers
// whose images changed, every five minutes or when woken.
func (m *Module) Run(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for {
		if err := m.Check(ctx); err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "Vulnerabilities: check failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-m.wake:
			// Let a burst of deployments finish first.
			select {
			case <-ctx.Done():
				return
			case <-time.After(15 * time.Second):
			}
		}
	}
}

// actor is the administrator automatic executions run as.
func (m *Module) actor(ctx context.Context) (platform.User, error) {
	var u platform.User
	err := m.DB.QueryRow(ctx, `SELECT id,username,role FROM users WHERE role='admin' AND status='active' ORDER BY created_at,id LIMIT 1`).Scan(&u.ID, &u.Username, &u.Role)
	return u, err
}

// Check does one round of the watcher's work.
func (m *Module) Check(ctx context.Context) error {
	if m.Scanner == nil {
		return nil
	}
	s, err := m.settings(ctx)
	if err != nil {
		return err
	}
	u, err := m.actor(ctx)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if s.AutoRefresh {
		var attempt *time.Time
		if err = m.DB.QueryRow(ctx, `SELECT refresh_attempt FROM vuln_settings`).Scan(&attempt); err != nil {
			return err
		}
		checkCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		_, db, versionErr := m.Scanner.Version(checkCtx)
		cancel()
		due := versionErr == nil && (db == nil || db.NextUpdate == nil || m.now().After(*db.NextUpdate))
		// After a failed or recent attempt, wait an hour.
		if due && (attempt == nil || m.now().Sub(*attempt) > time.Hour) {
			if _, err = m.Jobs.Enqueue(ctx, u, "vulnerability.refresh", "vulnerability-database", "Refresh the advisory database", struct{}{}); err != nil && !errors.Is(err, jobs.ErrBusy) {
				return err
			}
		}
	}
	if s.AutoRefresh {
		var fetched, attempt *time.Time
		if err = m.DB.QueryRow(ctx, `SELECT kev_fetched,intel_attempt FROM vuln_settings`).Scan(&fetched, &attempt); err != nil {
			return err
		}
		// Exploitation data is published daily.
		if (fetched == nil || m.now().Sub(*fetched) > 24*time.Hour) && (attempt == nil || m.now().Sub(*attempt) > time.Hour) {
			if _, err = m.Jobs.Enqueue(ctx, u, "vulnerability.intel", "vulnerability-intel", "Refresh exploitation data", struct{}{}); err != nil && !errors.Is(err, jobs.ErrBusy) {
				return err
			}
		}
	}
	// Expired exceptions stop covering their findings.
	if err = m.applyExceptions(ctx, io.Discard); err != nil {
		return err
	}
	// Remediation runs whose window has come, plans whose approval
	// expired, findings due for a fix check, weekly reports and retention.
	if err = m.ReconcileRuns(ctx); err != nil {
		return err
	}
	if err = m.startScheduled(ctx); err != nil {
		return err
	}
	if err = m.expireApprovals(ctx); err != nil {
		return err
	}
	if err = m.queueRechecks(ctx); err != nil {
		return err
	}
	g, err := m.governance(ctx)
	if err != nil {
		return err
	}
	if err = m.weekly(ctx, g); err != nil {
		slog.ErrorContext(ctx, "Vulnerabilities: weekly report failed", "error", err)
	}
	if err = m.prune(ctx, g); err != nil {
		return err
	}
	// Findings of images no server uses any more, including those left
	// open before scans resolved them.
	if err = m.reconcileUndeployed(ctx); err != nil {
		return err
	}
	// The scheduled full scan, a setting of its own.
	if err = m.scheduledScans(ctx, s, u); err != nil {
		return err
	}
	if !s.AutoScan {
		return nil
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM environments WHERE kind='docker' ORDER BY name`)
	if err != nil {
		return err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	for _, id := range ids {
		changed, err := m.changed(ctx, id, s.Scope)
		if err != nil || !changed {
			continue
		}
		p, err := m.PrepareScan(ctx, id, false, "inventory change")
		if err != nil {
			continue
		}
		if _, err = m.Jobs.Enqueue(ctx, u, p.Kind, p.Resource, p.Label, p.Payload); errors.As(err, new(*jobs.StoppedError)) {
			// A kill switch is on: a later tick looks again.
			return nil
		} else if err != nil && !errors.Is(err, jobs.ErrBusy) {
			return err
		}
	}
	return nil
}

// changed reports whether a server has images not in its last scan. Servers
// that are offline are left for later.
func (m *Module) changed(ctx context.Context, id, scope string) (bool, error) {
	env, credentials, err := m.Environments.Get(ctx, id)
	if err != nil {
		return false, err
	}
	callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var images map[string][]imageUse
	e, err := containers.NewEngine(callCtx, env, credentials, m.Environments.AgentTransport)
	if err == nil {
		defer e.Close()
		images, err = inventory(callCtx, e, scope)
	}
	if err != nil && m.onWindows(ctx, env.Endpoint) {
		// Without Docker there, Windows itself is scanned once, and then
		// by the full scan.
		var seen bool
		err = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM vuln_coverage WHERE environment_id::text=$1)`, id).Scan(&seen)
		return !seen, err
	}
	if err != nil {
		return false, err
	}
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT a.identity FROM vuln_links l JOIN vuln_artifacts a ON a.id=l.artifact_id WHERE l.environment_id::text=$1 AND a.kind='image'`, id)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	scanned := map[string]bool{}
	for rows.Next() {
		var identity string
		if err = rows.Scan(&identity); err != nil {
			return false, err
		}
		scanned[identity] = true
	}
	for image := range images {
		if !scanned[image] {
			return true, nil
		}
	}
	return false, rows.Err()
}
