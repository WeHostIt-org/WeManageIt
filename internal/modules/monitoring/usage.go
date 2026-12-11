package monitoring

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// Usage is one host metrics sample: CPU and memory use in percent. Memory
// is -1 when the Server reported no memory total. At is when Core received
// the sample (its own clock, never the agent's).
type Usage struct {
	At     time.Time
	CPU    float64
	Memory float64
}

// UsagePerServer bounds the samples read for one Server: one every five
// seconds for an hour, more than the autoscaler's longest window needs.
const UsagePerServer = 720

// UsageSince reads the newest samples of each of servers since a time, at
// most perServer each, so a Server that sends many samples can neither
// make the read unbounded nor push the other Servers' samples out of it.
func UsageSince(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, servers []string, since time.Time, perServer int) (map[string][]Usage, error) {
	out := map[string][]Usage{}
	if len(servers) == 0 {
		return out, nil
	}
	if perServer <= 0 || perServer > UsagePerServer {
		perServer = UsagePerServer
	}
	rows, err := q.Query(ctx, `SELECT e.id,x.at,x.cpu,x.memory FROM unnest($1::text[]) AS e(id)
 CROSS JOIN LATERAL (SELECT h.at,h.cpu,CASE WHEN h.memory_total>0 THEN h.memory_used*100.0/h.memory_total ELSE -1 END AS memory
  FROM host_metrics h WHERE h.environment_id=e.id::uuid AND h.at >= $2 ORDER BY h.at DESC LIMIT $3) x`, servers, since, perServer)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var s Usage
		var cpu float32
		if err := rows.Scan(&id, &s.At, &cpu, &s.Memory); err != nil {
			return nil, err
		}
		s.CPU = float64(cpu)
		out[id] = append(out[id], s)
	}
	return out, rows.Err()
}
