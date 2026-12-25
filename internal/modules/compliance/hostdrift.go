package compliance

import (
	"context"
	"strings"
	"time"
)

// HostDrift is how far a Server is from the approved baseline that applies
// to it, and when it was last compared.
type HostDrift struct {
	Baseline string
	Open     int
	At       time.Time
}

// HostDrifts lists, by Server, every one an approved baseline applies to.
// One never scanned has a zero At.
func (m *Module) HostDrifts(ctx context.Context) (map[string]HostDrift, error) {
	out := map[string]HostDrift{}
	list, err := m.loadBaselines(ctx)
	if err != nil {
		return nil, err
	}
	approved := false
	for _, b := range list {
		approved = approved || b.Status == "approved"
	}
	if !approved {
		return out, nil
	}
	servers, err := m.servers(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := m.DB.Query(ctx, `SELECT f.asset,f.collected_at,(SELECT count(*) FROM compliance_drift d WHERE d.detector='host' AND d.asset=f.asset AND d.resolved_at IS NULL) FROM compliance_facts f WHERE f.asset LIKE 'server:%'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	seen := map[string]HostDrift{}
	for rows.Next() {
		var asset string
		var d HostDrift
		if err := rows.Scan(&asset, &d.At, &d.Open); err != nil {
			return nil, err
		}
		seen[strings.TrimPrefix(asset, "server:")] = d
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for _, s := range servers {
		if s.Agent == "" {
			continue
		}
		b, ok := m.baselineFor(ctx, m.describe(ctx, ServerKey(s.ID)))
		if !ok {
			continue
		}
		d := seen[s.ID]
		d.Baseline = b.Name
		if b.ApprovedAt != nil && d.At.Before(*b.ApprovedAt) {
			// Approved since the last scan: not compared with it yet.
			d.Open, d.At = 0, time.Time{}
		}
		out[s.ID] = d
	}
	return out, nil
}
