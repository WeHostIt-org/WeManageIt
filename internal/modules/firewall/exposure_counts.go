package firewall

import (
	"context"
	"time"
)

// ExposureCounts are a Server's exposure findings that still need someone
// (open or acknowledged; suppressed and resolved ones are left out), for
// modules that rank Servers by risk (Security analytics' Assessments,
// docs/ASSESSMENTS.md).
type ExposureCounts struct {
	Open      int        `json:"open"`
	High      int        `json:"high"`
	CheckedAt *time.Time `json:"checkedAt"`
}

// ExposureCounts counts exposure findings per Server among envs. Every
// Server in envs is in the map; one never checked has no CheckedAt.
func (m *Module) ExposureCounts(ctx context.Context, envs []string) (map[string]ExposureCounts, error) {
	out := map[string]ExposureCounts{}
	for _, id := range envs {
		out[id] = ExposureCounts{}
	}
	if len(envs) == 0 {
		return out, nil
	}
	rows, err := m.DB.Query(ctx, `SELECT environment_id::text,count(*),count(*) FILTER (WHERE severity='high') FROM sec_exposure_findings
 WHERE environment_id::text=ANY($1) AND status IN ('open','acknowledged') GROUP BY 1`, envs)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id string
		var c ExposureCounts
		if err := rows.Scan(&id, &c.Open, &c.High); err != nil {
			rows.Close()
			return nil, err
		}
		out[id] = c
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows, err = m.DB.Query(ctx, `SELECT environment_id::text,checked_at FROM fw_exposure_hosts WHERE environment_id::text=ANY($1)`, envs)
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
		c.CheckedAt = &at
		out[id] = c
	}
	return out, rows.Err()
}
