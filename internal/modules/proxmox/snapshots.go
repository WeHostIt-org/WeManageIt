package proxmox

// Snapshot retention (Phase 3): a list of every guest's snapshots across a
// cluster with their age, kind and owner; a clean-up that previews what it
// would remove and removes only what the retention settings allow, never
// a snapshot named to keep or one a guest was rolled back to until someone
// reviews it; a daily schedule; and alerts for old snapshots and long
// chains, off by default.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
)

// ClusterSnapshot is one snapshot of a guest. Keep says why it is never
// removed automatically; RemoveAt is when the clean-up may remove it.
type ClusterSnapshot struct {
	VMID        int        `json:"vmid"`
	Guest       string     `json:"guest"`
	Node        string     `json:"node"`
	Type        string     `json:"type"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	TakenAt     *time.Time `json:"takenAt"`
	AgeDays     int        `json:"ageDays"`
	Kind        string     `json:"kind"`
	Owner       string     `json:"owner"`
	Chain       int        `json:"chain"`
	RAM         bool       `json:"ram"`
	RolledBack  bool       `json:"rolledBack"`
	Reviewed    bool       `json:"reviewed"`
	Keep        string     `json:"keep"`
	RemoveAt    *time.Time `json:"removeAt"`
	Due         bool       `json:"due"`
}

// SnapshotList is a cluster's snapshots and the guests that could not be
// read.
type SnapshotList struct {
	Snapshots []ClusterSnapshot `json:"snapshots"`
	Errors    []string          `json:"errors"`
	LastRun   *SnapshotRun      `json:"lastRun"`
}

// SnapshotRun is a clean-up's result.
type SnapshotRun struct {
	Trigger     string    `json:"trigger"`
	Removed     int       `json:"removed"`
	Kept        int       `json:"kept"`
	Failed      int       `json:"failed"`
	Evidence    string    `json:"evidence"`
	RequestedBy string    `json:"requestedBy"`
	At          time.Time `json:"at"`
}

type snapKey struct {
	vmid int
	name string
}

// collectSnapshots reads every guest's snapshots and judges each against
// the retention settings.
func (m *Module) collectSnapshots(ctx context.Context, cluster string, s GuestSettings) (SnapshotList, error) {
	out := SnapshotList{Snapshots: []ClusterSnapshot{}, Errors: []string{}}
	inv, err := m.Inventory(ctx, cluster)
	if err != nil {
		return out, err
	}
	c, _, err := m.Connect(ctx, cluster)
	if err != nil {
		return out, err
	}
	owners, rolled, reviewed, updates := map[snapKey]string{}, map[snapKey]bool{}, map[snapKey]bool{}, map[snapKey]bool{}
	if rows, err := m.DB.Query(ctx, `SELECT vmid,target,action,requested_by FROM proxmox_operations
 WHERE integration_id::text=$1 AND action IN ('snapshot','rollback') AND status='succeeded'`, cluster); err == nil {
		for rows.Next() {
			var k snapKey
			var action, by string
			if rows.Scan(&k.vmid, &k.name, &action, &by) == nil {
				if action == "snapshot" {
					owners[k] = by
				} else {
					rolled[k] = true
				}
			}
		}
		rows.Close()
	}
	// Update snapshots are the ones Core recorded taking, not any snapshot
	// with the name.
	if rows, err := m.DB.Query(ctx, `SELECT p.vmid,COALESCE(r.report->>'snapshot',''),r.status FROM proxmox_update_runs r JOIN proxmox_update_plans p ON p.id=r.plan_id
 WHERE p.integration_id::text=$1`, cluster); err == nil {
		for rows.Next() {
			var k snapKey
			var status string
			if rows.Scan(&k.vmid, &k.name, &status) == nil && k.name != "" {
				updates[k] = true
				if status == "rolled-back" {
					rolled[k] = true
				}
			}
		}
		rows.Close()
	}
	if rows, err := m.DB.Query(ctx, `SELECT vmid,name FROM proxmox_snapshot_reviews WHERE integration_id::text=$1`, cluster); err == nil {
		for rows.Next() {
			var k snapKey
			if rows.Scan(&k.vmid, &k.name) == nil {
				reviewed[k] = true
			}
		}
		rows.Close()
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	now := m.now()
	for _, g := range inv.Guests {
		if g.Template {
			continue
		}
		wg.Add(1)
		go func(g Guest) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			snaps, parent, err := c.snapshots(ctx, g)
			var protected bool
			if err == nil {
				// A protected guest's snapshots are never removed; when its
				// protection cannot be read, it counts as protected.
				cfg, cerr := c.readConfig(ctx, g)
				protected = cerr != nil || cfg.Protected
			}
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				out.Errors = append(out.Errors, fmt.Sprintf("%s (%d): %s", guestName(g), g.VMID, err.Error()))
				return
			}
			for _, sn := range snaps {
				k := snapKey{g.VMID, sn.Name}
				cs := ClusterSnapshot{VMID: g.VMID, Guest: guestName(g), Node: g.Node, Type: g.Type, Name: clean(sn.Name, 64), Description: clean(sn.Description, 500),
					TakenAt: sn.TakenAt, Chain: len(snaps), RAM: sn.RAM, RolledBack: rolled[k], Reviewed: reviewed[k]}
				days := s.KeepOtherDays
				switch {
				case updates[k]:
					cs.Kind, cs.Owner, days = "update", "Guest updates", s.KeepUpdateDays
				case owners[k] != "":
					cs.Kind, cs.Owner, days = "manual", owners[k], s.KeepManualDays
				default:
					cs.Kind = "other"
				}
				if sn.TakenAt != nil {
					cs.AgeDays = int(now.Sub(*sn.TakenAt).Hours() / 24)
				}
				switch {
				case protected:
					cs.Keep = "The guest is protected"
				case keptByName(s.KeepNames, sn.Name):
					cs.Keep = "Named to keep"
				case cs.RolledBack && sn.Name == parent:
					cs.Keep = "The guest runs from it since a rollback"
				case cs.RolledBack && !cs.Reviewed:
					cs.Keep = "Rolled back to; kept until reviewed"
				case days == 0:
					cs.Keep = "No limit for this kind"
				case sn.TakenAt == nil:
					cs.Keep = "Proxmox gives no time for it"
				default:
					at := sn.TakenAt.Add(time.Duration(days) * 24 * time.Hour)
					cs.RemoveAt, cs.Due = &at, !now.Before(at)
				}
				out.Snapshots = append(out.Snapshots, cs)
			}
		}(g)
	}
	wg.Wait()
	sort.Slice(out.Snapshots, func(i, j int) bool {
		a, b := out.Snapshots[i], out.Snapshots[j]
		if a.VMID != b.VMID {
			return a.VMID < b.VMID
		}
		return a.Name < b.Name
	})
	sort.Strings(out.Errors)
	return out, nil
}

// keptByName matches a snapshot name against the names to keep, where *
// matches any text.
func keptByName(patterns []string, name string) bool {
	for _, p := range patterns {
		if ok, _ := path.Match(p, name); ok {
			return true
		}
	}
	return false
}

func (m *Module) lastSnapshotRun(ctx context.Context, cluster string) *SnapshotRun {
	var r SnapshotRun
	if m.DB.QueryRow(ctx, `SELECT trigger,removed,kept,failed,evidence,requested_by,at FROM proxmox_snapshot_runs WHERE integration_id::text=$1 ORDER BY at DESC LIMIT 1`, cluster).
		Scan(&r.Trigger, &r.Removed, &r.Kept, &r.Failed, &r.Evidence, &r.RequestedBy, &r.At) != nil {
		return nil
	}
	return &r
}

func (m *Module) clusterSnapshots(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.guestSettings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the settings")
		return
	}
	list, err := m.collectSnapshots(r.Context(), r.PathValue("id"), s)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	list.LastRun = m.lastSnapshotRun(r.Context(), r.PathValue("id"))
	platform.JSON(w, 200, list)
}

// CleanupInput previews (DryRun) or runs a clean-up; Confirm is the
// cluster's name. Snapshots are the ones the preview showed: the run
// removes only those, and only if they are still due.
type CleanupInput struct {
	DryRun    bool          `json:"dryRun"`
	Confirm   string        `json:"confirm"`
	Snapshots []SnapshotRef `json:"snapshots"`
}

// SnapshotRef names one snapshot of a guest.
type SnapshotRef struct {
	VMID int    `json:"vmid"`
	Name string `json:"name"`
}

type cleanupJob struct {
	Integration string        `json:"integration"`
	Trigger     string        `json:"trigger"`
	RequestedBy string        `json:"requestedBy"`
	Only        []SnapshotRef `json:"only,omitempty"`
}

func (m *Module) cleanupSnapshots(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in CleanupInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	cluster := r.PathValue("id")
	var name string
	if m.DB.QueryRow(ctx, `SELECT name FROM proxmox_integrations WHERE id::text=$1`, cluster).Scan(&name) != nil {
		platform.Error(w, 404, "Integration not found")
		return
	}
	if in.DryRun {
		s, err := m.guestSettings(ctx)
		if err != nil {
			platform.Error(w, 500, "Could not load the settings")
			return
		}
		list, err := m.collectSnapshots(ctx, cluster, s)
		if err != nil {
			platform.Error(w, 502, err.Error())
			return
		}
		list.Snapshots = slices.DeleteFunc(list.Snapshots, func(s ClusterSnapshot) bool { return !s.Due })
		platform.JSON(w, 200, list)
		return
	}
	if strings.TrimSpace(in.Confirm) != name {
		platform.Error(w, 400, "Type "+name+" to confirm")
		return
	}
	if len(in.Snapshots) == 0 || len(in.Snapshots) > 5000 {
		platform.Error(w, 400, "Preview the clean-up first; it removes only the snapshots the preview showed")
		return
	}
	if m.Recent != nil && !m.Recent(w, r) {
		return
	}
	u := platform.CurrentUser(r)
	if m.ChangeGate != nil {
		if err := m.ChangeGate(ctx, u, "proxmox.snapshot.cleanup", "Clean up snapshots on "+name); err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
	}
	j, err := m.Jobs.Enqueue(ctx, u, "proxmox.snapshot-cleanup", "proxmox:"+cluster+":snapshots", "Clean up snapshots on "+name,
		cleanupJob{Integration: cluster, Trigger: "manual", RequestedBy: u.Username, Only: in.Snapshots})
	platform.Audit(m.DB, r, "proxmox.snapshot.cleanup", cluster, map[bool]string{true: "success", false: "failed"}[err == nil])
	jobs.Accepted(w, j, err)
}

// ReviewInput marks a snapshot a guest was rolled back to as reviewed, so
// the clean-up may remove it once it is due.
type ReviewInput struct {
	VMID int    `json:"vmid"`
	Name string `json:"name"`
}

func (m *Module) reviewSnapshot(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ReviewInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.VMID <= 0 || !snapshotPattern.MatchString(in.Name) && !strings.HasPrefix(in.Name, "wmi-update-") {
		platform.Error(w, 400, "Choose a snapshot")
		return
	}
	u := platform.CurrentUser(r)
	_, err := m.DB.Exec(r.Context(), `INSERT INTO proxmox_snapshot_reviews(integration_id,vmid,name,reviewed_by,reviewed_at) VALUES($1,$2,$3,$4,$5)
 ON CONFLICT (integration_id,vmid,name) DO UPDATE SET reviewed_by=EXCLUDED.reviewed_by,reviewed_at=EXCLUDED.reviewed_at`, r.PathValue("id"), in.VMID, in.Name, u.Username, m.now())
	if err != nil {
		platform.Error(w, 500, "Could not record the review")
		return
	}
	_ = platform.WriteAudit(r.Context(), m.DB, platform.Entry(r, "proxmox.snapshot.review", fmt.Sprintf("%s/%d", r.PathValue("id"), in.VMID), "success", map[string]any{"snapshot": in.Name}))
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// runSnapshotCleanup removes the snapshots that are due: for a manual run
// only those its preview showed. Each removal is a guest operation queued
// under the guest's own key, so it waits for any other operation on the
// guest and shows in Activity. A scheduled run asks the Change Calendar
// each time and is skipped, with a note, when it refuses.
func (m *Module) runSnapshotCleanup(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var j cleanupJob
	if json.Unmarshal(raw, &j) != nil {
		return errors.New("Invalid snapshot clean-up")
	}
	run := SnapshotRun{Trigger: j.Trigger, RequestedBy: j.RequestedBy, At: m.now()}
	evidence := []string{}
	note := func(format string, args ...any) {
		line := fmt.Sprintf(format, args...)
		evidence = append(evidence, line)
		fmt.Fprintln(out, line)
	}
	actor := platform.User{Username: firstNonEmpty(j.RequestedBy, "Snapshot clean-up"), Role: "admin"}
	record := func() {
		run.Evidence = tail(strings.Join(evidence, "\n"))
		done := context.WithoutCancel(ctx)
		_, _ = m.DB.Exec(done, `INSERT INTO proxmox_snapshot_runs(integration_id,trigger,removed,kept,failed,evidence,requested_by,at) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
			j.Integration, run.Trigger, run.Removed, run.Kept, run.Failed, run.Evidence, run.RequestedBy, run.At)
		_ = platform.WriteAudit(done, m.DB, platform.AuditEntry{Actor: firstNonEmpty(j.RequestedBy, "system"), Action: "proxmox.snapshot.cleanup.run", Resource: j.Integration,
			Outcome: map[bool]string{true: "success", false: "failure"}[run.Failed == 0], Details: map[string]any{"queued": run.Removed, "kept": run.Kept, "failed": run.Failed, "trigger": run.Trigger}})
		_ = live.Publish(done, m.DB, "/proxmox/"+j.Integration+"/operations")
	}
	if j.Trigger == "schedule" && m.ChangeGate != nil {
		if err := m.ChangeGate(ctx, actor, "proxmox.snapshot.cleanup", "Scheduled snapshot clean-up"); err != nil {
			note("Skipped: the Change Calendar refused the clean-up (%s).", err.Error())
			record()
			return nil
		}
	}
	s, err := m.guestSettings(ctx)
	if err != nil {
		return err
	}
	list, err := m.collectSnapshots(ctx, j.Integration, s)
	if err != nil {
		return err
	}
	var only map[snapKey]bool
	if j.Trigger != "schedule" {
		only = map[snapKey]bool{}
		for _, ref := range j.Only {
			only[snapKey{ref.VMID, ref.Name}] = true
		}
	}
	for _, e := range list.Errors {
		note("Could not read %s; its snapshots were left alone.", e)
	}
	for _, sn := range list.Snapshots {
		if !sn.Due || only != nil && !only[snapKey{sn.VMID, sn.Name}] {
			run.Kept++
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		g := Guest{VMID: sn.VMID, Node: sn.Node, Type: sn.Type, Name: sn.Guest}
		if err := m.queueRemoval(ctx, actor, j.Integration, g, sn.Name); err != nil {
			run.Failed++
			note("Could not queue the removal of %s of %s (%d): %s", sn.Name, sn.Guest, sn.VMID, err.Error())
			continue
		}
		run.Removed++
		note("Queued the removal of %s of %s (%d), %d days old.", sn.Name, sn.Guest, sn.VMID, sn.AgeDays)
	}
	note("Queued %d removals, kept %d, failed %d.", run.Removed, run.Kept, run.Failed)
	record()
	if run.Failed > 0 {
		return fmt.Errorf("%d snapshot removals could not be queued", run.Failed)
	}
	return nil
}

// queueRemoval queues one snapshot's removal as a guest operation, under
// the guest's job key.
func (m *Module) queueRemoval(ctx context.Context, u platform.User, cluster string, g Guest, name string) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	op := platform.ID()
	if _, err = tx.Exec(ctx, `INSERT INTO proxmox_operations(id,integration_id,node,vmid,type,guest,action,target,options,status,requested_by,created_at)
 VALUES($1,$2,$3,$4,$5,$6,'delsnapshot',$7,'{"cleanup":true}','queued',$8,$9)`, op, cluster, g.Node, g.VMID, g.Type, g.Name, name, u.Username, m.now()); err != nil {
		return err
	}
	// The clean-up was cleared with the Change Calendar as a whole.
	j, err := m.Jobs.EnqueueTx(platform.WithChangeChecked(ctx), tx, u, "proxmox.operation", fmt.Sprintf("proxmox:%s:%d", cluster, g.VMID),
		fmt.Sprintf("Delete snapshot %s of %s (%d)", name, guestName(g), g.VMID), operationJob{Operation: op})
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE proxmox_operations SET job_id=$2 WHERE id=$1`, op, j.ID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// SweepSnapshots runs, about hourly per cluster, the snapshot alerts and
// the scheduled clean-up. Several Core replicas claim each hour once.
func (m *Module) SweepSnapshots(ctx context.Context) {
	s, err := m.guestSettings(ctx)
	if err != nil || !s.OldAlert && s.ChainAlert == 0 && !s.Cleanup && !s.OrphanAlert && s.SnapshotShare == 0 {
		if err == nil {
			m.resolveSnapshotAlerts(ctx)
		}
		return
	}
	rows, err := m.DB.Query(ctx, `UPDATE proxmox_integrations SET snapshots_at=now() WHERE snapshots_at IS NULL OR snapshots_at <= now()-interval '55 minutes'
 RETURNING id::text,name`)
	if err != nil {
		return
	}
	type due struct{ id, name string }
	var list []due
	for rows.Next() {
		var d due
		if rows.Scan(&d.id, &d.name) == nil {
			list = append(list, d)
		}
	}
	rows.Close()
	for _, d := range list {
		if ctx.Err() != nil {
			return
		}
		sctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		m.sweepCluster(sctx, d.id, d.name, s)
		cancel()
	}
}

func (m *Module) sweepCluster(ctx context.Context, id, name string, s GuestSettings) {
	m.orphanAlert(ctx, id, name)
	m.snapshotSpaceAlert(ctx, id, name, s.SnapshotShare)
	if s.OldAlert || s.ChainAlert > 0 {
		list, err := m.collectSnapshots(ctx, id, s)
		if err == nil {
			old, chains := []string{}, map[string]bool{}
			for _, sn := range list.Snapshots {
				if s.OldAlert && sn.AgeDays >= s.OldDays {
					old = append(old, fmt.Sprintf("%s on %s (%d days)", sn.Name, sn.Guest, sn.AgeDays))
				}
				if s.ChainAlert > 0 && sn.Chain > s.ChainAlert {
					chains[fmt.Sprintf("%s (%d snapshots)", sn.Guest, sn.Chain)] = true
				}
			}
			if m.Alert != nil {
				_ = m.Alert(ctx, "proxmox-snapshots:"+id+":old", id, name, "warning", fmt.Sprintf("%d snapshots on %s are older than %d days", len(old), name, s.OldDays),
					summarize(old), len(old) > 0)
				long := slices.Sorted(func(yield func(string) bool) {
					for k := range chains {
						if !yield(k) {
							return
						}
					}
				})
				_ = m.Alert(ctx, "proxmox-snapshots:"+id+":chain", id, name, "warning", fmt.Sprintf("%d guests on %s have more than %d snapshots", len(long), name, s.ChainAlert),
					summarize(long), len(long) > 0)
			}
		}
	}
	if !s.Cleanup || m.Jobs == nil || m.now().Hour() != s.CleanupHour {
		return
	}
	var recent bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM proxmox_snapshot_runs WHERE integration_id::text=$1 AND trigger='schedule' AND at > now()-interval '20 hours')`, id).Scan(&recent)
	if recent {
		return
	}
	// The run itself asks the Change Calendar, and records a skip.
	if _, err := m.Jobs.Enqueue(platform.WithChangeChecked(ctx), platform.User{Username: "Snapshot clean-up", Role: "admin"}, "proxmox.snapshot-cleanup", "proxmox:"+id+":snapshots",
		"Scheduled snapshot clean-up on "+name, cleanupJob{Integration: id, Trigger: "schedule"}); err != nil {
		slog.WarnContext(ctx, "Proxmox: could not start the scheduled snapshot clean-up", "cluster", name, "error", err)
	}
}

// resolveSnapshotAlerts closes the snapshot alerts once all are off.
func (m *Module) resolveSnapshotAlerts(ctx context.Context) {
	if m.OpenAlerts == nil || m.Alert == nil {
		return
	}
	keys, err := m.OpenAlerts(ctx, "proxmox-snapshots:")
	if err != nil {
		return
	}
	for _, k := range keys {
		parts := strings.Split(k, ":")
		if len(parts) == 3 {
			_ = m.Alert(ctx, k, parts[1], "", "warning", "", "", false)
		}
	}
}

func summarize(items []string) string {
	if len(items) > 10 {
		return strings.Join(items[:10], "; ") + fmt.Sprintf("; and %d more", len(items)-10)
	}
	return strings.Join(items, "; ")
}
