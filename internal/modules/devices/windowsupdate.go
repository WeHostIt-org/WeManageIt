package devices

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// Who decides when Windows devices install updates (docs/WINDOWS.md). A
// group's choice reaches its devices when they are connected; one that is
// in no such group any more, or became personal, decides for itself again.

// UpdatesView is a Windows device's Windows Update: what it says now.
type UpdatesView struct {
	agentprotocol.WindowsUpdates
	// Wanted is who should decide, by the device's groups; Problem is why
	// the device has not taken it on.
	Wanted  string `json:"wanted"`
	Problem string `json:"problem"`
}

func (m *Module) serveWindowsUpdates(w http.ResponseWriter, r *http.Request) {
	d, err := m.find(r, "write")
	if err != nil {
		answer(w, err)
		return
	}
	if d.OSFamily != "windows" {
		answer(w, bad("Only Windows has this"))
		return
	}
	out := UpdatesView{Wanted: agentprotocol.UpdatesByWindows}
	groups, err := m.updatesByCore(r.Context())
	if err != nil {
		answer(w, err)
		return
	}
	if groups[d.ID] && d.Ownership != "personal" {
		out.Wanted = agentprotocol.UpdatesByCore
	}
	if err := m.DB.QueryRow(r.Context(), `SELECT updates_problem FROM devices WHERE environment_id=$1::uuid`, d.ID).Scan(&out.Problem); err != nil {
		answer(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	if err := m.Ask(ctx, d.ID, agentprotocol.DeviceUpdatesRead, nil, &out.WindowsUpdates); err != nil {
		answer(w, &problem{status: 502, text: err.Error()})
		return
	}
	if out.History == nil {
		out.History = []agentprotocol.WindowsUpdateHistory{}
	}
	out.History, _ = cut(out.History, 200)
	for i := range out.History {
		h := &out.History[i]
		h.Title, h.Why, h.At = clean(h.Title, 300), clean(h.Why, 300), when(h.At)
		h.State = oneOf(h.State, "failed", "installed", "partly", "failed", "cancelled", "running")
	}
	tidyPolicy(&out.Policy)
	platform.JSON(w, 200, out)
}

func tidyPolicy(p *agentprotocol.WindowsUpdatePolicy) {
	p.Decides, p.Server = oneOf(p.Decides, agentprotocol.UpdatesByWindows, agentprotocol.UpdatesByCore), clean(p.Server, 200)
	p.Managers, _ = cut(p.Managers, 10)
	for i := range p.Managers {
		p.Managers[i] = clean(p.Managers[i], 80)
	}
}

// updatesByCore are the devices whose groups let Core decide.
func (m *Module) updatesByCore(ctx context.Context) (map[string]bool, error) {
	out := map[string]bool{}
	groups, err := m.groups(ctx, nil)
	if err != nil {
		return nil, err
	}
	for _, g := range groups {
		if g.UpdatesBy == agentprotocol.UpdatesByCore {
			for _, id := range g.members {
				out[id] = true
			}
		}
	}
	return out, nil
}

// decideUpdates tells connected Windows devices who decides, where that
// differs from what they last took on.
func (m *Module) decideUpdates(ctx context.Context) error {
	want, err := m.updatesByCore(ctx)
	if err != nil {
		return err
	}
	type row struct {
		ID, By, Ownership string
	}
	rows, err := m.DB.Query(ctx, `SELECT d.environment_id::text,d.updates_by,d.ownership FROM devices d JOIN agents a ON a.id=d.environment_id
 WHERE d.os_family='windows' AND a.approved AND NOT a.revoked AND (d.updates_tried_at IS NULL OR d.updates_tried_at<$1::timestamptz-$2::interval)`, m.now(), retry.String())
	if err != nil {
		return err
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[row])
	if err != nil {
		return err
	}
	for _, d := range list {
		to := agentprotocol.UpdatesByWindows
		if want[d.ID] && d.Ownership != "personal" {
			to = agentprotocol.UpdatesByCore
		}
		if to == d.By || m.Online == nil || !m.Online(ctx, d.ID) || m.Asleep != nil && m.Asleep(ctx, d.ID) {
			continue
		}
		if _, err := m.DB.Exec(ctx, `UPDATE devices SET updates_tried_at=$2 WHERE environment_id=$1::uuid`, d.ID, m.now()); err != nil {
			return err
		}
		ask, cancel := context.WithTimeout(ctx, time.Minute)
		err := m.Ask(ask, d.ID, agentprotocol.DeviceUpdatesWrite, agentprotocol.WindowsUpdatePolicy{Decides: to}, nil)
		cancel()
		if err != nil {
			slog.InfoContext(ctx, "Devices: who decides when Windows updates was not set", "device", d.ID, "error", err)
			if _, err := m.DB.Exec(ctx, `UPDATE devices SET updates_problem=$2 WHERE environment_id=$1::uuid`, d.ID, clean(err.Error(), 300)); err != nil {
				return err
			}
			continue
		}
		if _, err := m.DB.Exec(ctx, `UPDATE devices SET updates_by=$2,updates_problem='',updates_tried_at=NULL WHERE environment_id=$1::uuid`, d.ID, to); err != nil {
			return err
		}
		_ = platform.WriteAudit(ctx, m.DB, platform.AuditEntry{Actor: "WeManageIt", Action: "device.updates.policy", Resource: "environment:" + d.ID, Outcome: "success", Details: map[string]any{"decides": to}})
	}
	return nil
}
