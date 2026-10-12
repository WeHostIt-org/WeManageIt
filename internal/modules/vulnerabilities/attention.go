package vulnerabilities

import (
	"context"
	"strconv"

	"wemanageit/internal/platform"
)

// AttentionCounts are the open findings that call for action, for the
// dashboard: P1 and P2 priorities, known exploited and overdue ones.
// Findings with an exception, disputed ones and those outside the user's
// servers are left out, as on the vulnerabilities page.
type AttentionCounts struct {
	P1, P2, Exploited, Overdue int
}

// Attention counts the actionable open findings u may see.
func (m *Module) Attention(ctx context.Context, u platform.User) (AttentionCounts, error) {
	var c AttentionCounts
	sc, err := m.scopeOf(ctx, u)
	if err != nil {
		return c, err
	}
	args := []any{}
	arg := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	err = m.DB.QueryRow(ctx, `SELECT count(*) FILTER (WHERE f.bucket='P1'),count(*) FILTER (WHERE f.bucket='P2'),count(*) FILTER (WHERE f.kev),
 count(*) FILTER (WHERE COALESCE(f.due_at<now(),false) AND f.workflow NOT IN ('mitigated','verified'))
 FROM vuln_findings f WHERE f.resolved_at IS NULL AND NOT f.disputed AND f.exception_id IS NULL AND `+sc.artifactClause("f.artifact_id", arg), args...).
		Scan(&c.P1, &c.P2, &c.Exploited, &c.Overdue)
	return c, err
}
