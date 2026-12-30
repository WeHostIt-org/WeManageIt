package cloud

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
)

// Scale-in (CP5) removes servers from a pool only when they are certainly
// the pool's own and empty. WeManageIt cannot move workloads off a plain
// Server, so the pool never empties one: it picks a server that is already
// empty, sets it aside (drains it: it no longer counts in the signal) and
// watches it for the drain time. If anything appears on it the drain ends;
// if it stays empty, one destroy is asked for, which goes through the same
// single path as a person's destroy and is checked again before it is
// sent.

// workFresh is how old a Server's engine state may be for it to count as
// empty when the autoscaler decides; sendFresh how old the engine's own
// answer may be at the last check, just before the delete is sent.
const (
	workFresh = 10 * time.Minute
	sendFresh = time.Minute
)

// Workload is what a Server's engine runs and keeps.
type Workload struct {
	Containers int
	Volumes    int
	At         time.Time
}

// removable says why a member may not be removed by its pool, or "" when
// it may: created by this pool through the create's own answer, enrolled,
// linked to its Server, not protected and no volumes at the provider.
func removable(x member) string {
	switch {
	case x.origin != "created" || x.ownership != "this":
		return "it was not created by WeManageIt"
	case x.bound != "answer":
		return "its provider ID was recovered from tags, not from the create's answer"
	case x.state != "enrolled" || x.env == "":
		return "it is not an enrolled Server"
	case x.protected:
		return "it is protected"
	case x.volumes > 0:
		return "it has data volumes attached"
	}
	return ""
}

// empty says why a Server is not certainly empty, or "" when it is: its
// engine answered within workFresh (sendFresh when fresh, asked afresh)
// and has no containers (in any state) and no volumes.
func (m *Module) empty(ctx context.Context, env string, fresh bool) string {
	if m.Workloads == nil {
		return "what it runs cannot be read in this edition"
	}
	w, err := m.Workloads(ctx, env, fresh)
	if err != nil {
		return "what it runs could not be read"
	}
	switch {
	case fresh && (m.now().Sub(w.At) > sendFresh || w.At.After(m.now().Add(sendFresh))):
		return "its engine did not answer just now"
	case m.now().Sub(w.At) > workFresh:
		return "what it runs was last read more than 10 minutes ago"
	case w.Containers > 0:
		return fmt.Sprintf("it has %d containers", w.Containers)
	case w.Volumes > 0:
		return fmt.Sprintf("it has %d Docker volumes", w.Volumes)
	}
	return ""
}

// drainStep follows a drain under way: it ends it when the server is no
// longer removable, or no longer empty once it was, waits out the drain
// time, then decides to remove the server. With a wait set, a server that
// still has guests is first given that long for the last one to leave.
func (m *Module) drainStep(ctx context.Context, p Pool, c Connection, list []member, least int, now time.Time) (decision, bool) {
	for _, x := range list {
		if x.drainAt == nil {
			continue
		}
		why := removable(x)
		switch {
		case !p.ScaleIn:
			why = "scaling in is off"
		case !c.Destroy:
			why = "the connection does not allow destroying servers"
		case len(list) <= least:
			why = "the pool is at its least servers"
		case x.flow && x.event == eventDrain && x.setup == "failed":
			why = "its Flow could not set it aside"
		case x.flow && x.event == eventLeave && x.setup == "failed":
			why = "its Flow could not take it out of use"
		}
		if why == "" && x.flow && (x.event != eventDrain || x.setup != "done") {
			return none("Waiting for the Flow of "+x.name+" to set it aside", "", len(list)), true
		}
		if why == "" {
			busy := m.vacant(ctx, x.env, x.host, false)
			waits := time.Duration(p.Policy.WaitHours) * time.Hour
			switch {
			case busy == "" && x.emptyAt == nil:
				_, _ = m.DB.Exec(ctx, `UPDATE cloud_servers SET drain_empty_at=$2 WHERE id::text=$1 AND drain_at IS NOT NULL`, x.id, now)
				x.emptyAt = &now
			case busy != "" && x.emptyAt != nil:
				why = busy
			case busy != "" && now.Sub(*x.drainAt) >= waits:
				why = fmt.Sprintf("after %d hours %s", p.Policy.WaitHours, busy)
			case busy != "":
				return none("Waiting for "+x.name+" to empty, until "+x.drainAt.Add(waits).Format("2 Jan 15:04 UTC")+": "+busy, "", len(list)), true
			}
		}
		if why != "" {
			return decision{action: "undrain", server: x.id, target: len(list), reason: "Stopped draining " + x.name + ": " + why}, true
		}
		until := x.emptyAt.Add(time.Duration(p.DrainMinutes) * time.Minute)
		if now.Before(until) {
			return none("Draining "+x.name+" until "+until.Format("15:04 UTC")+"; it stays only while it is empty", "", len(list)), true
		}
		return decision{action: "in", server: x.id, count: 1, target: len(list) - 1,
			reason: fmt.Sprintf("remove %s: drained for %d minutes and still empty", x.name, p.DrainMinutes)}, true
	}
	return decision{}, false
}

// inStep decides on a signal to scale in: it picks the newest member that
// is removable and empty, and that the pool's guests can spare, and starts
// draining it. When none is empty and the policy waits for guests to
// leave, it picks the one with the fewest.
func (m *Module) inStep(ctx context.Context, p Pool, c Connection, list []member, sig Signal, free room, least int, because string, now time.Time) decision {
	size := len(list)
	held := because == ""
	if held {
		because = "the pool is held at fewer servers"
	}
	say := strings.ToUpper(because[:1]) + because[1:]
	switch {
	case !p.ScaleIn:
		return none(say+"; scaling in is off for this pool", sig.Text, size)
	case size <= least:
		return none(say+"; the pool is at its least servers", sig.Text, size)
	case !c.Destroy:
		return none(say+"; the connection does not allow destroying servers", sig.Text, size)
	}
	last := p.LastInAt
	if p.LastOutAt != nil && (last == nil || p.LastOutAt.After(*last)) {
		last = p.LastOutAt
	}
	if !held && last != nil && now.Sub(*last) < time.Duration(p.CooldownInMinutes)*time.Minute {
		return none(say+"; waiting before a scale-in", sig.Text, size)
	}
	var fewest *member
	needed := false
	for i, x := range list {
		if removable(x) != "" || x.flow && x.setup != "done" {
			continue
		}
		if !free.spare(p, x.id) {
			needed = true
			continue
		}
		if m.vacant(ctx, x.env, x.host, false) == "" {
			return decision{action: "drain", server: x.id, count: 1, target: size - 1, signal: sig.Text, reason: "drain " + x.name + ": " + because, empty: true}
		}
		if p.Policy.WaitHours > 0 && x.host != nil && now.Sub(x.host.At) <= reportFresh && (fewest == nil || x.host.Guests < fewest.host.Guests) {
			fewest = &list[i]
		}
	}
	switch {
	case fewest != nil:
		return decision{action: "drain", server: fewest.id, count: 1, target: size - 1, signal: sig.Text,
			reason: fmt.Sprintf("drain %s and wait up to %d hours for its %d guests to leave: %s", fewest.name, p.Policy.WaitHours, fewest.host.Guests, because)}
	case needed:
		return none(say+"; the room of every server is still needed", sig.Text, size)
	}
	return none(say+"; no server of the pool is empty and its own to remove", sig.Text, size)
}

// scaleIn carries out a drain, the end of a drain or a removal.
func (m *Module) scaleIn(ctx context.Context, p Pool, now time.Time, d decision, sends *int) {
	if d.action != "in" {
		m.markDrain(ctx, p, now, d)
		return
	}
	c, err := m.connection(ctx, p.ProviderID)
	if err != nil {
		return
	}
	sv, err := m.server(ctx, d.server)
	if err != nil {
		return
	}
	if *sends <= 0 {
		m.record(ctx, p, now, none("Other pools used this round's changes; next round", d.signal, p.Size), nil)
		return
	}
	servers := []string{sv.EnvironmentID}
	if err := m.gate(ctx, autoscaler, "cloud.server.destroy", "Remove "+sv.Name+" from cloud pool "+p.Name+" on "+c.Name, servers, true); err != nil {
		// A freeze ends the drain: the server goes back to work rather than
		// standing aside until the calendar opens.
		m.markDrain(ctx, p, now, decision{action: "undrain", server: sv.ID, target: p.Size, signal: d.signal, reason: "Stopped draining " + sv.Name + ": the change calendar refuses its removal: " + clip(err.Error(), 200)})
		return
	}
	st, _, err := m.settings(ctx)
	if err != nil || st.Paused {
		return
	}
	least, _, err := m.least(ctx, p, now)
	if err != nil {
		return
	}
	fields := map[string]string{"name": sv.Name, "externalId": sv.ExternalID, "pool": p.Name}
	if p.Policy.FinalSnapshot {
		if why := m.finalSnapshot(ctx, st, sv, c); why != "" {
			m.record(ctx, p, now, none(why, d.signal, p.Size), nil)
			return
		}
		fields["finalSnapshot"] = "wanted"
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return
	}
	defer tx.Rollback(ctx)
	if err = m.lockProvider(ctx, tx, c.ID); err != nil {
		return
	}
	if ok, err := m.claimEvaluation(ctx, tx, p); err != nil || !ok {
		return
	}
	if m.recentDestroys(ctx, tx, c.ID) >= destroyCap {
		_ = tx.Rollback(ctx)
		m.record(ctx, p, now, none(fmt.Sprintf("At most %d servers are destroyed on a connection in an hour", destroyCap), d.signal, p.Size), nil)
		return
	}
	// The record again, fresh, under the lock: still this pool's, still
	// draining, and everything destroyable asks.
	list, err := m.members(ctx, tx, p.ID)
	if err != nil {
		return
	}
	var x *member
	for i := range list {
		if list[i].id == sv.ID && list[i].drainAt != nil {
			x = &list[i]
		}
	}
	if x == nil || removable(*x) != "" || destroyable(sv, c) != "" || sv.PoolID != p.ID || len(list) <= least {
		return
	}
	opID := platform.ID()
	state := "queued"
	if p.Mode == "propose" || st.ApproveDestroy {
		state = "approval"
	}
	req, _ := json.Marshal(fields)
	if _, err = tx.Exec(ctx, `INSERT INTO cloud_operations(id,provider_id,server_id,kind,origin,state,request,requested_by,requested_by_id,created_at,pool_id)
 VALUES($1::uuid,$2::uuid,$3::uuid,'destroy','autoscale',$4,$5,'autoscaler','autoscaler',$6,$7)`, opID, c.ID, sv.ID, state, req, now, p.ID); err != nil {
		return
	}
	if state == "approval" {
		if err := m.openApproval(ctx, tx, st, autoscaler, opID, "Remove "+sv.Name+" from cloud pool "+p.Name,
			fmt.Sprintf("The autoscaler asks to destroy %s (%s, %s) on %s, drained and empty, from pool %s: %s. It cannot be undone.", sv.Name, sv.Type, sv.Location, c.Name, p.Name, d.reason)); err != nil {
			return
		}
		d.reason = "Asked to " + d.reason + "; waiting in Approvals"
	} else {
		d.reason = "Asked to " + d.reason
	}
	if err = m.writeDecision(ctx, tx, p, now, d, []string{opID}); err != nil {
		return
	}
	if err = platform.WriteAudit(ctx, tx, platform.AuditEntry{Actor: autoscaler.Username, ActorID: autoscaler.ID, Action: "cloud.pool.scale_in", Resource: p.ID, Outcome: "success",
		Details: map[string]any{"pool": p.Name, "mode": p.Mode, "server": sv.Name, "externalId": sv.ExternalID, "operation": opID, "reason": d.reason}}); err != nil {
		return
	}
	if err = live.Publish(ctx, tx, "/cloud"); err != nil || tx.Commit(ctx) != nil {
		return
	}
	*sends--
	m.syncSoon("")
}

// markDrain starts or ends a drain.
func (m *Module) markDrain(ctx context.Context, p Pool, now time.Time, d decision) {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return
	}
	defer tx.Rollback(ctx)
	if ok, err := m.claimEvaluation(ctx, tx, p); err != nil || !ok {
		return
	}
	q := `UPDATE cloud_servers SET drain_at=$3 WHERE id::text=$1 AND pool_id::text=$2 AND drain_at IS NULL AND state='enrolled'`
	if d.empty {
		q = `UPDATE cloud_servers SET drain_at=$3,drain_empty_at=$3 WHERE id::text=$1 AND pool_id::text=$2 AND drain_at IS NULL AND state='enrolled'`
	}
	if d.action == "undrain" {
		q = `UPDATE cloud_servers SET drain_at=NULL,drain_empty_at=NULL WHERE id::text=$1 AND pool_id::text=$2 AND $3::timestamptz IS NOT NULL`
	}
	if tag, err := tx.Exec(ctx, q, d.server, p.ID, now); err != nil || tag.RowsAffected() == 0 {
		return
	}
	if d.action == "drain" {
		d.reason = "Started to " + d.reason
	}
	if err = m.writeDecision(ctx, tx, p, now, d, nil); err != nil {
		return
	}
	if err = live.Publish(ctx, tx, "/cloud"); err == nil {
		_ = tx.Commit(ctx)
	}
}

// poolMayRemove is checked, for a destroy the autoscaler asked for, with
// the rest of mayDestroy, and again (fresh) after the provider's tags are
// proved, immediately before the DELETE: the pool still scales in and is
// above its least servers, the server is still the pool's own enrolled
// server by record, still drained, and certainly empty. fresh asks the
// Server's engine itself rather than the cache.
func (m *Module) poolMayRemove(ctx context.Context, o opRow, sv Server, fresh bool) string {
	var scaleIn, paused bool
	var mode, state string
	var live int
	if err := m.DB.QueryRow(ctx, `SELECT scale_in,mode,state,paused,(SELECT count(*) FROM cloud_servers s WHERE s.pool_id=l.id AND s.state = ANY($2))
 FROM cloud_pools l WHERE id::text=$1 AND archived_at IS NULL`, o.poolID, liveStates).Scan(&scaleIn, &mode, &state, &paused, &live); err != nil {
		return "The pool is gone"
	}
	p, err := m.pool(ctx, m.DB, o.poolID)
	if err != nil {
		return "The pool is gone"
	}
	least, _, err := m.least(ctx, p, m.now())
	if err != nil {
		return "Could not read the pool's scheduled capacity"
	}
	switch {
	case paused:
		return "The pool is paused"
	case live <= least:
		return "The pool is at its least servers"
	case sv.State != "enrolled":
		return "The server is not an enrolled Server"
	case !scaleIn:
		return "The pool no longer scales in"
	case mode != "propose" && mode != "act":
		return "The pool's autoscaling is no longer on"
	case state != "ok":
		return "The pool's autoscaling stopped"
	case o.poolID == "" || sv.PoolID != o.poolID:
		return "The server is not this pool's"
	case sv.Bound != "answer":
		return "The server's provider ID was recovered from tags"
	case sv.DrainAt == nil:
		return "The server is no longer drained"
	case sv.EnvironmentID == "":
		return "The server is not linked to its Server"
	}
	if why := m.vacant(ctx, sv.EnvironmentID, sv.Host, fresh); why != "" {
		return "The server is not certainly empty: " + why
	}
	return ""
}
