package cloud

import (
	"context"
	"net/http"
	"time"

	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
)

// HostReport is how full a server is, as a game panel or anything else
// that places guests on it says. A Flow sends it (the node Report Cloud
// Capacity), so Cloud needs to know no panel.
type HostReport struct {
	// Kind names the panel, such as pterodactyl.
	Kind string `json:"kind"`
	// MemoryMB is what guests may use on it, UsedMB what they were given.
	MemoryMB int `json:"memoryMb"`
	UsedMB   int `json:"usedMb"`
	// FreePorts are its free allocations.
	FreePorts int `json:"freePorts"`
	Guests    int `json:"guests"`
	Players   int `json:"players"`
	// Maintenance says it takes no new guests.
	Maintenance bool      `json:"maintenance"`
	At          time.Time `json:"at"`
}

// busy says why a server is not free of guests by its report, or "". A
// server nothing ever reported on is judged by its engine alone.
func (h *HostReport) busy(now time.Time) string {
	switch {
	case h == nil:
		return ""
	case now.Sub(h.At) > reportFresh:
		return "its panel last reported more than 10 minutes ago"
	case h.Players > 0:
		return itoa(h.Players) + " players are on it"
	case h.Guests > 0:
		return "its panel has " + itoa(h.Guests) + " guests on it"
	}
	return ""
}

// ReportInput is what a Flow knows about one server: how full it is, what
// it earns a month, or both.
type ReportInput struct {
	Host *HostReport `json:"host"`
	// Revenue is what the guests on it bring in a month, in the
	// connection's currency.
	Revenue *string `json:"revenue"`
}

// reportServer takes a report. It changes nothing by itself, but a pool
// may add or remove servers because of it, so it needs the Create right.
func (m *Module) reportServer(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	if !m.may(ctx, u, ProvisionRight) {
		platform.Error(w, 403, "Reporting on a cloud server needs the Create Cloud Servers right")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	var in ReportInput
	if !platform.Decode(w, r, &in) {
		return
	}
	s, ok := m.visible(w, r, viewer{user: u, admin: u.Role == "admin"}, r.PathValue("id"))
	if !ok {
		return
	}
	if in.Host == nil && in.Revenue == nil {
		platform.Error(w, 400, "Report how full the server is, what it earns, or both")
		return
	}
	now := m.now().UTC()
	if h := in.Host; h != nil {
		for _, n := range []int{h.MemoryMB, h.UsedMB, h.FreePorts, h.Guests, h.Players} {
			if n < 0 || n > 1<<30 {
				platform.Error(w, 400, "A report has no negative or impossible numbers")
				return
			}
		}
		if _, err := m.DB.Exec(ctx, `UPDATE cloud_servers SET host_kind=$2,host_memory_mb=$3,host_used_mb=$4,host_free_ports=$5,host_guests=$6,host_players=$7,host_maintenance=$8,host_at=$9 WHERE id::text=$1`,
			s.ID, clip(h.Kind, 40), h.MemoryMB, h.UsedMB, h.FreePorts, h.Guests, h.Players, h.Maintenance, now); err != nil {
			platform.Error(w, 500, "Could not save the report")
			return
		}
	}
	if in.Revenue != nil {
		v, err := parseMicros(*in.Revenue)
		if err != nil || v < 0 || v > 1_000_000*1_000_000 {
			platform.Error(w, 400, "Revenue is an amount such as 120 or 79.90")
			return
		}
		if _, err := m.DB.Exec(ctx, `UPDATE cloud_servers SET revenue=$2,revenue_by=$3,revenue_at=$4 WHERE id::text=$1`, s.ID, v, u.Username, now); err != nil {
			platform.Error(w, 500, "Could not save the report")
			return
		}
	}
	_ = live.Publish(ctx, m.DB, "/cloud")
	out, _ := m.server(ctx, s.ID)
	platform.JSON(w, 200, out)
}

// QueueInput is how many orders wait for a server in a pool, and the
// memory they ask for together.
type QueueInput struct {
	Orders   int `json:"orders"`
	MemoryMB int `json:"memoryMb"`
}

func (m *Module) reportQueue(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	if !m.may(ctx, u, ProvisionRight) {
		platform.Error(w, 403, "Reporting on a pool needs the Create Cloud Servers right")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<10)
	var in QueueInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Orders < 0 || in.Orders > 100000 || in.MemoryMB < 0 || in.MemoryMB > 1<<30 {
		platform.Error(w, 400, "A report has no negative or impossible numbers")
		return
	}
	id := r.PathValue("id")
	tag, err := m.DB.Exec(ctx, `UPDATE cloud_pools SET queued_orders=$2,queued_memory_mb=$3,queued_at=$4 WHERE id::text=$1 AND archived_at IS NULL`, id, in.Orders, in.MemoryMB, m.now().UTC())
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "There is no such pool")
		return
	}
	_ = live.Publish(ctx, m.DB, "/cloud")
	p, _ := m.pool(ctx, m.DB, id)
	platform.JSON(w, 200, p)
}

// vacant says why a server is not certainly free of guests, or "" when it
// is: by its panel's report, and by its own engine.
func (m *Module) vacant(ctx context.Context, env string, h *HostReport, fresh bool) string {
	if why := h.busy(m.now()); why != "" {
		return why
	}
	return m.empty(ctx, env, fresh)
}
