package vulnerabilities

import (
	"context"
	"slices"
	"time"

	"wemanageit/internal/platform"
)

// BurnDay is open findings at the end of a day (UTC).
type BurnDay struct {
	Day  string
	Open int
}

// BurnDown is how a period went for the findings of some servers: new and
// fixed findings and the open count at the end of each day, for Security
// analytics' reports (docs/SECURITY-REPORTS.md). Findings disputed or
// covered by an exception today are left out of every day, so the line
// matches the dashboard's open count now.
type BurnDown struct {
	Days        []BurnDay
	Opened      int
	Fixed       int
	OpenAtStart int
	OpenNow     int
}

// BurnDown counts findings of envs over from-to, limited to the servers u
// may see in vulnerability data (Policy → Access). ok is false when u may
// see none of envs.
func (m *Module) BurnDown(ctx context.Context, u platform.User, envs []string, from, to time.Time) (BurnDown, bool, error) {
	sc, err := m.scopeOf(ctx, u)
	if err != nil {
		return BurnDown{}, false, err
	}
	if !sc.all {
		envs = slices.DeleteFunc(slices.Clone(envs), func(id string) bool { return !slices.Contains(sc.envs, id) })
	}
	if len(envs) == 0 {
		return BurnDown{}, false, nil
	}
	const findings = `WITH f AS (SELECT DISTINCT f.id,f.first_seen,f.resolved_at FROM vuln_findings f JOIN vuln_links l ON l.artifact_id=f.artifact_id
 WHERE l.environment_id::text=ANY($1) AND NOT f.disputed AND f.exception_id IS NULL)`
	b := BurnDown{Days: []BurnDay{}}
	if err = m.DB.QueryRow(ctx, findings+` SELECT count(*) FILTER (WHERE first_seen >= $2 AND first_seen < $3),
 count(*) FILTER (WHERE resolved_at >= $2 AND resolved_at < $3),
 count(*) FILTER (WHERE first_seen < $2 AND (resolved_at IS NULL OR resolved_at >= $2)),
 count(*) FILTER (WHERE resolved_at IS NULL) FROM f`, envs, from, to).Scan(&b.Opened, &b.Fixed, &b.OpenAtStart, &b.OpenNow); err != nil {
		return b, false, err
	}
	rows, err := m.DB.Query(ctx, findings+` SELECT to_char(d,'YYYY-MM-DD'),(SELECT count(*) FROM f WHERE f.first_seen < (d+interval '1 day') AT TIME ZONE 'UTC'
 AND (f.resolved_at IS NULL OR f.resolved_at >= (d+interval '1 day') AT TIME ZONE 'UTC'))
 FROM generate_series(date_trunc('day',$2::timestamptz AT TIME ZONE 'UTC'),date_trunc('day',$3::timestamptz AT TIME ZONE 'UTC'),interval '1 day') d ORDER BY d`, envs, from, to)
	if err != nil {
		return b, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var d BurnDay
		if err := rows.Scan(&d.Day, &d.Open); err != nil {
			return b, false, err
		}
		b.Days = append(b.Days, d)
	}
	return b, true, rows.Err()
}
