package vulnerabilities

import (
	"context"
	"time"
)

// prune removes records older than the policy keeps, at most once a day:
// resolved findings with their history, scan history (keeping each SBOM's
// latest), gate decisions, finished remediation runs, AI drafts, report
// deliveries, backup run history (keeping each policy's latest) and
// remediation plans (cleanPlans).
func (m *Module) prune(ctx context.Context, g Governance) error {
	var last *time.Time
	if err := m.DB.QueryRow(ctx, `SELECT pruned_at FROM vuln_settings`).Scan(&last); err != nil {
		return err
	}
	if last != nil && m.now().Sub(*last) < 24*time.Hour {
		return nil
	}
	r := g.Retention
	statements := []struct {
		days int
		sql  string
	}{
		{r.ResolvedDays, `DELETE FROM vuln_findings WHERE resolved_at<$1`},
		{r.ScanDays, `DELETE FROM vuln_scans s WHERE at<$1 AND id<>(SELECT id FROM vuln_scans l WHERE l.artifact_id=s.artifact_id ORDER BY at DESC LIMIT 1)`},
		{r.DecisionDays, `DELETE FROM vuln_gate_decisions WHERE at<$1`},
		{r.RunDays, `DELETE FROM vuln_runs WHERE finished_at<$1`},
		{r.DraftDays, `DELETE FROM vuln_drafts WHERE created_at<$1`},
		{r.ReportDays, `DELETE FROM vuln_reports WHERE at<$1`},
	}
	// Backup runs are pruned only where the edition runs backup policies:
	// elsewhere (WeSecureIt) their history stays as it is, inactive.
	if m.backupsIncluded() && m.hasTable(ctx, "backup_runs") {
		statements = append(statements, struct {
			days int
			sql  string
		}{r.BackupRunDays, `DELETE FROM backup_runs b WHERE finished_at<$1 AND id<>(SELECT id FROM backup_runs l WHERE l.policy_id=b.policy_id ORDER BY started_at DESC LIMIT 1)`})
	}
	for _, s := range statements {
		if s.days <= 0 {
			continue
		}
		if _, err := m.DB.Exec(ctx, s.sql, m.now().AddDate(0, 0, -s.days)); err != nil {
			return err
		}
	}
	if err := m.cleanPlans(ctx, r); err != nil {
		return err
	}
	_, err := m.DB.Exec(ctx, `UPDATE vuln_settings SET pruned_at=$1`, m.now())
	return err
}

// weekly sends the weekly report and asks for the weekly AI draft when due.
func (m *Module) weekly(ctx context.Context, g Governance) error {
	if !g.Reports.Weekly {
		return nil
	}
	var sent, drafted *time.Time
	if err := m.DB.QueryRow(ctx, `SELECT report_sent,ai_weekly FROM vuln_settings`).Scan(&sent, &drafted); err != nil {
		return err
	}
	if weeklyDue(g.Reports, m.now(), sent) && m.Notify != nil {
		if _, err := m.sendReport(ctx, "summary", "system"); err != nil {
			return err
		}
		if _, err := m.DB.Exec(ctx, `UPDATE vuln_settings SET report_sent=$1`, m.now()); err != nil {
			return err
		}
	}
	if g.AI.Enabled && g.AI.Weekly && g.AI.HasKey && weeklyDue(g.Reports, m.now(), drafted) {
		u, err := m.actor(ctx)
		if err != nil {
			return nil
		}
		if _, err = m.queueDraft(ctx, u, DraftRequest{Kind: "weekly"}); err != nil {
			return err
		}
		if _, err = m.DB.Exec(ctx, `UPDATE vuln_settings SET ai_weekly=$1`, m.now()); err != nil {
			return err
		}
	}
	return nil
}
