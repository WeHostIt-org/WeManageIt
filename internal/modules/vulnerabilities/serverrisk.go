package vulnerabilities

import (
	"context"
	"slices"
	"time"

	"wemanageit/internal/platform"
)

// ServerCounts are a server's open findings, as the dashboard counts them
// (not disputed, excepted or resolved), for modules that rank servers by
// risk (Security analytics' Assessments, docs/ASSESSMENTS.md).
type ServerCounts struct {
	Open         int        `json:"open"`
	P1           int        `json:"p1"`
	P2           int        `json:"p2"`
	KEV          int        `json:"kev"`
	Overdue      int        `json:"overdue"`
	FixAvailable int        `json:"fixAvailable"`
	ScannedAt    *time.Time `json:"scannedAt"`
}

// ServerCounts counts open findings per server among envs, limited to the
// servers u may see in vulnerability data (Policy → Access). A server
// outside that scope is left out of the map; one in scope that was never
// scanned has no ScannedAt.
func (m *Module) ServerCounts(ctx context.Context, u platform.User, envs []string) (map[string]ServerCounts, error) {
	sc, err := m.scopeOf(ctx, u)
	if err != nil {
		return nil, err
	}
	if !sc.all {
		envs = slices.DeleteFunc(slices.Clone(envs), func(id string) bool { return !slices.Contains(sc.envs, id) })
	}
	out := map[string]ServerCounts{}
	for _, id := range envs {
		out[id] = ServerCounts{}
	}
	if len(envs) == 0 {
		return out, nil
	}
	rows, err := m.DB.Query(ctx, `SELECT l.environment_id::text,count(*),count(*) FILTER (WHERE f.bucket='P1'),count(*) FILTER (WHERE f.bucket='P2'),
 count(*) FILTER (WHERE f.kev),count(*) FILTER (WHERE COALESCE(f.due_at<now(),false) AND f.workflow NOT IN ('mitigated','verified')),
 count(*) FILTER (WHERE f.fix_state='available')
 FROM vuln_findings f JOIN (SELECT DISTINCT artifact_id,environment_id FROM vuln_links WHERE environment_id::text=ANY($1)) l ON l.artifact_id=f.artifact_id
 WHERE `+openFilter+` GROUP BY 1`, envs)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id string
		var c ServerCounts
		if err := rows.Scan(&id, &c.Open, &c.P1, &c.P2, &c.KEV, &c.Overdue, &c.FixAvailable); err != nil {
			rows.Close()
			return nil, err
		}
		out[id] = c
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = m.DB.Query(ctx, `SELECT environment_id::text,scanned_at FROM vuln_coverage WHERE environment_id::text=ANY($1)`, envs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var at time.Time
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		c := out[id]
		c.ScannedAt = &at
		out[id] = c
	}
	return out, rows.Err()
}
