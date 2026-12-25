package errortracking

import (
	"context"
	"strconv"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform/intake"
	"wemanageit/internal/platform/tenant"
)

// Limits protect the platform from what applications and tenants send. Its
// administrators set them.
type Limits struct {
	// Concurrent is how many requests with events each Core works on at
	// once, and ConcurrentProject how many of them may be one project's.
	Concurrent        int `json:"concurrent"`
	ConcurrentProject int `json:"concurrentProject"`
	// MapStorage is how many bytes of source maps, packed as they are kept,
	// each tenant and the platform itself may have. A tenant's plan or
	// quota goes before it.
	MapStorage int64 `json:"mapStorage"`
}

// Reading one event takes up to about 20 MB for a moment.
var defaultLimits = Limits{Concurrent: 16, ConcurrentProject: 4, MapStorage: 2 << 30}

func (l *Limits) check() string {
	switch {
	case l.Concurrent < 2 || l.Concurrent > 256:
		return "Work on 2 to 256 requests at once"
	case l.ConcurrentProject < 1 || l.ConcurrentProject > l.Concurrent:
		return "One project's share is at least 1 and at most the whole number of requests"
	case l.MapStorage < 1<<20 || l.MapStorage > 1<<50:
		return "Keep 1 MiB to 1 PiB of source maps"
	}
	return ""
}

// seats are the places a request takes. One address or one tenant with many
// projects does not get all of them either.
func (l Limits) seats(p *known, address string) []intake.Seat {
	return []intake.Seat{{Key: "", Most: l.Concurrent}, {Key: "p:" + p.ID, Most: l.ConcurrentProject},
		{Key: "a:" + intake.Network(address), Most: l.ConcurrentProject},
		{Key: "t:" + strconv.FormatInt(int64(p.tenant), 10), Most: max((l.Concurrent+1)/2, l.ConcurrentProject)}}
}

// mapStorage is how many bytes of source maps a tenant may keep, and
// mapsKept how many it does.
func (m *Module) mapStorage(ctx context.Context, id tenant.ID) int64 {
	if id != tenant.Platform && m.MapLimit != nil {
		if most := m.MapLimit(ctx, id); most != nil {
			return *most
		}
	}
	return m.Limits.Get(ctx).MapStorage
}

func mapsKept(ctx context.Context, q interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}, id int64) (n int64, err error) {
	err = q.QueryRow(ctx, `SELECT COALESCE(sum(octet_length(body)),0)::bigint FROM error_sourcemaps WHERE tenant_id=$1`, id).Scan(&n)
	return
}
