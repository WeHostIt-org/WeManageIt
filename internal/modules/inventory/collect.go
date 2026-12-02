package inventory

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
)

// volatile facts change without anything happening to the asset (uptime,
// a status line), so they are kept but neither fingerprinted nor recorded
// in history (§5.4).
var volatile = map[string]bool{"uptime": true, "status": true, "lastSeen": true, "startedAt": true, "usage": true, "checkedAt": true, "lastBackup": true, "lastRun": true}

// maxName bounds names, and maxFacts the JSON of one asset's facts.
const (
	maxName  = 200
	maxFacts = 16 << 10
)

// sourceAssetBudget bounds what one source may report (§6.1).
var sourceAssetBudget = 50000

type existing struct {
	id, key, scope, state string
	fingerprint           []byte
	facts                 map[string]any
	missed                int
}

type event struct {
	name string
	data map[string]any
}

// fingerprint covers what makes an asset different: name, guard,
// workspace, the facts that are not volatile and the identifiers.
func fingerprint(a Asset) []byte {
	facts := map[string]any{}
	for k, v := range a.Facts {
		if !volatile[k] {
			facts[k] = v
		}
	}
	ids := make([]string, 0, len(a.Identifiers))
	for _, i := range a.Identifiers {
		ids = append(ids, i.Scheme+"="+i.Value+"/"+itoa(i.Strength)+"/"+boolText(i.Trusted))
	}
	sort.Strings(ids)
	h := sha256.New()
	h.Write(jsonOf([]any{a.Name, a.Kind, a.PermKind, a.PermID, a.WorkspaceID, facts, ids}))
	return h.Sum(nil)
}

func boolText(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

// factDiff is {"fact": [old, new]} for facts that changed and are not
// volatile.
func factDiff(old, new map[string]any) map[string]any {
	diff := map[string]any{}
	for k, v := range new {
		if volatile[k] {
			continue
		}
		if o, ok := old[k]; !ok || string(jsonOf(o)) != string(jsonOf(v)) {
			diff[k] = []any{old[k], v}
		}
	}
	for k, o := range old {
		if _, ok := new[k]; !ok && !volatile[k] {
			diff[k] = []any{o, nil}
		}
	}
	return diff
}

// clean checks and bounds a source's assets: keys of the right form, one
// asset per key, names and facts within limits.
func clean(assets []Asset) []Asset {
	seen := map[string]int{}
	out := make([]Asset, 0, len(assets))
	for _, a := range assets {
		kind, _, ok := strings.Cut(a.Key, ":")
		if !ok || a.Kind == "" || kind == "" {
			continue
		}
		if a.Name == "" {
			a.Name = a.Key
		}
		if len(a.Name) > maxName {
			a.Name = a.Name[:maxName]
		}
		if a.Facts == nil {
			a.Facts = map[string]any{}
		}
		if len(jsonOf(a.Facts)) > maxFacts {
			a.Facts = map[string]any{"truncated": true}
		}
		if i, dup := seen[a.Key]; dup {
			out[i] = a
			continue
		}
		seen[a.Key] = len(out)
		out = append(out, a)
	}
	return out
}

// Collect runs one source and applies what it reports (§6.1).
func (m *Module) Collect(ctx context.Context, s Source) error {
	started := time.Now()
	_, _ = m.DB.Exec(ctx, `INSERT INTO inventory_sources(source,last_started) VALUES($1,now()) ON CONFLICT(source) DO UPDATE SET last_started=now()`, s.Name)
	b, err := s.Collect(ctx)
	if err == nil && len(b.Assets) > sourceAssetBudget {
		err = errors.New("The source reported more than " + itoa(sourceAssetBudget) + " assets; collection stopped")
	}
	if err != nil {
		_, _ = m.DB.Exec(ctx, `UPDATE inventory_sources SET last_finished=now(),duration_ms=$2,error=$3 WHERE source=$1`, s.Name, time.Since(started).Milliseconds(), trim(err.Error(), 500))
		return err
	}
	events, changed, err := m.apply(ctx, s.Name, b)
	unreachable := b.Unreachable
	if unreachable == nil {
		unreachable = []string{}
	}
	msg := ""
	if err != nil {
		msg = trim(err.Error(), 500)
	}
	_, _ = m.DB.Exec(ctx, `UPDATE inventory_sources SET last_finished=now(),duration_ms=$2,error=$3,unreachable=$4,
 assets=(SELECT count(*) FROM inventory_assets WHERE source=$1 AND state<>'removed'),edges=(SELECT count(*) FROM inventory_edges WHERE source=$1 AND state='active') WHERE source=$1`,
		s.Name, time.Since(started).Milliseconds(), msg, jsonOf(unreachable))
	if err != nil {
		return err
	}
	if changed {
		m.bump()
		// Collection is background work the API does not see, so open asset
		// pages (and their Relationships panels) are told here.
		if err := live.Publish(ctx, m.DB, "/inventory/assets"); err != nil {
			slog.ErrorContext(ctx, "Inventory: could not publish a live update", "error", err)
		}
	}
	if s.Name == "import:backstage" {
		m.applyImported(ctx)
	}
	if m.Publish != nil {
		for _, e := range events {
			m.Publish(ctx, e.name, e.data)
		}
	}
	return nil
}

func trim(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func actorKind(source string) string {
	if strings.HasPrefix(source, "plugin:") {
		return "plugin"
	}
	return "discovery"
}

// apply writes a batch in one transaction: assets, identifiers, removals,
// then edges.
func (m *Module) apply(ctx context.Context, source string, b Batch) ([]event, bool, error) {
	assets := clean(b.Assets)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback(ctx)
	old := map[string]existing{}
	rows, err := tx.Query(ctx, `SELECT id,key,scope,state,fingerprint,facts,missed FROM inventory_assets WHERE source=$1`, source)
	if err != nil {
		return nil, false, err
	}
	for rows.Next() {
		var e existing
		var facts []byte
		if err := rows.Scan(&e.id, &e.key, &e.scope, &e.state, &e.fingerprint, &facts, &e.missed); err != nil {
			rows.Close()
			return nil, false, err
		}
		_ = json.Unmarshal(facts, &e.facts)
		old[e.key] = e
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, false, err
	}
	actor := actorKind(source)
	var events []event
	changed := false
	seen := map[string]bool{}
	ids := map[string]string{}
	var touched []string
	for _, a := range assets {
		fp := fingerprint(a)
		seen[a.Key] = true
		e, ok := old[a.Key]
		var ws any
		if a.WorkspaceID != "" {
			ws = a.WorkspaceID
		}
		if !ok {
			id := platform.ID()
			// A key another source already reports stays with that source.
			tag, err := tx.Exec(ctx, `INSERT INTO inventory_assets(id,key,kind,source,source_ref,name,facts,fingerprint,perm_kind,perm_id,workspace_id,scope)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) ON CONFLICT(key) DO NOTHING`,
				id, a.Key, a.Kind, source, a.Ref, a.Name, jsonOf(a.Facts), fp, a.PermKind, a.PermID, ws, a.Scope)
			if err != nil {
				return nil, false, err
			}
			if tag.RowsAffected() == 0 {
				continue
			}
			ids[a.Key] = id
			if err := writeIdentifiers(ctx, tx, id, a.Identifiers); err != nil {
				return nil, false, err
			}
			if err := record(ctx, tx, id, actor, source, "created", map[string]any{"name": a.Name, "kind": a.Kind}, ""); err != nil {
				return nil, false, err
			}
			events = append(events, event{"inventory.asset.created", map[string]any{"id": id, "key": a.Key, "kind": a.Kind, "name": a.Name}})
			changed = true
			continue
		}
		ids[a.Key] = e.id
		if e.state != "present" {
			if _, err := tx.Exec(ctx, `UPDATE inventory_assets SET state='present',removed_at=NULL WHERE id=$1`, e.id); err != nil {
				return nil, false, err
			}
			if err := record(ctx, tx, e.id, actor, source, "restored", nil, ""); err != nil {
				return nil, false, err
			}
			changed = true
		}
		if string(e.fingerprint) == string(fp) {
			touched = append(touched, e.id)
			continue
		}
		if _, err := tx.Exec(ctx, `UPDATE inventory_assets SET kind=$2,source_ref=$3,name=$4,facts=$5,fingerprint=$6,perm_kind=$7,perm_id=$8,workspace_id=$9,scope=$10,
 missed=0,last_seen=now(),updated_at=now() WHERE id=$1`, e.id, a.Kind, a.Ref, a.Name, jsonOf(a.Facts), fp, a.PermKind, a.PermID, ws, a.Scope); err != nil {
			return nil, false, err
		}
		if err := writeIdentifiers(ctx, tx, e.id, a.Identifiers); err != nil {
			return nil, false, err
		}
		diff := factDiff(e.facts, a.Facts)
		change := "updated"
		if d, ok := diff["containerId"]; ok {
			change = "recreated"
			_ = d
		}
		if len(diff) > 0 {
			if err := record(ctx, tx, e.id, actor, source, change, diff, ""); err != nil {
				return nil, false, err
			}
			events = append(events, event{"inventory.asset.updated", map[string]any{"id": e.id, "key": a.Key, "kind": a.Kind, "change": change, "fields": keysOf(diff)}})
		}
		changed = true
	}
	if len(touched) > 0 {
		if _, err := tx.Exec(ctx, `UPDATE inventory_assets SET missed=0,last_seen=now() WHERE id=ANY($1)`, touched); err != nil {
			return nil, false, err
		}
	}
	// What the source no longer reports.
	unreachable := map[string]bool{}
	for _, s := range b.Unreachable {
		unreachable[s] = true
	}
	removedNow := map[string]bool{}
	for _, k := range b.Removed {
		removedNow[k] = true
	}
	for key, e := range old {
		if seen[key] || e.state == "removed" {
			continue
		}
		if !removedNow[key] && (!b.Complete || unreachable[e.scope]) {
			continue
		}
		if !removedNow[key] && e.missed+1 < 2 {
			if _, err := tx.Exec(ctx, `UPDATE inventory_assets SET missed=missed+1,state='missing' WHERE id=$1`, e.id); err != nil {
				return nil, false, err
			}
			continue
		}
		if _, err := tx.Exec(ctx, `UPDATE inventory_assets SET state='removed',removed_at=now(),missed=missed+1 WHERE id=$1`, e.id); err != nil {
			return nil, false, err
		}
		// Manual edges to it stay, for someone to review.
		if _, err := tx.Exec(ctx, `UPDATE inventory_edges SET state='stale' WHERE (from_id=$1 OR to_id=$1) AND origin IN ('manual','import') AND state='active'`, e.id); err != nil {
			return nil, false, err
		}
		if err := record(ctx, tx, e.id, actor, source, "removed", nil, ""); err != nil {
			return nil, false, err
		}
		events = append(events, event{"inventory.asset.removed", map[string]any{"id": e.id, "key": key}})
		changed = true
	}
	edgeEvents, edgesChanged, err := m.applyEdges(ctx, tx, source, b.Edges, ids)
	if err != nil {
		return nil, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, false, err
	}
	return append(events, edgeEvents...), changed || edgesChanged, nil
}

func keysOf(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func writeIdentifiers(ctx context.Context, tx pgx.Tx, id string, idents []Identifier) error {
	if _, err := tx.Exec(ctx, `DELETE FROM inventory_identifiers WHERE asset_id=$1`, id); err != nil {
		return err
	}
	seen := map[[2]string]bool{}
	for _, i := range idents {
		i.Scheme, i.Value = strings.TrimSpace(i.Scheme), normalize(i.Scheme, i.Value)
		if i.Scheme == "" || i.Value == "" || len(i.Value) > 300 || seen[[2]string{i.Scheme, i.Value}] {
			continue
		}
		seen[[2]string{i.Scheme, i.Value}] = true
		if i.Strength < 1 || i.Strength > 3 {
			i.Strength = strengthOf(i.Scheme)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO inventory_identifiers(asset_id,scheme,value,strength,trusted) VALUES($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, id, i.Scheme, i.Value, i.Strength, i.Trusted); err != nil {
			return err
		}
	}
	return nil
}

// record adds one history entry.
func record(ctx context.Context, q execer, assetID, actorKind, actor, change string, diff map[string]any, edgeID string) error {
	if diff == nil {
		diff = map[string]any{}
	}
	var edge any
	if edgeID != "" {
		edge = edgeID
	}
	_, err := q.Exec(ctx, `INSERT INTO inventory_changes(asset_id,actor_kind,actor,change,diff,edge_id) VALUES($1,$2,$3,$4,$5,$6)`, assetID, actorKind, actor, change, jsonOf(redactDiff(diff)), edge)
	return err
}

type edgeRow struct {
	id, state string
	missed    int
}

// applyEdges upserts a source's edges and expires those it stopped
// reporting (§4.3).
func (m *Module) applyEdges(ctx context.Context, tx pgx.Tx, source string, edges []Edge, ids map[string]string) ([]event, bool, error) {
	// Resolve endpoint keys the batch did not itself report.
	var need []string
	for _, e := range edges {
		for _, k := range []string{e.From, e.To} {
			if k != "" {
				if _, ok := ids[k]; !ok {
					need = append(need, k)
				}
			}
		}
	}
	if len(need) > 0 {
		slices.Sort(need)
		need = slices.Compact(need)
		rows, err := tx.Query(ctx, `SELECT key,id FROM inventory_assets WHERE key=ANY($1) AND state<>'removed'`, need)
		if err != nil {
			return nil, false, err
		}
		for rows.Next() {
			var k, id string
			if rows.Scan(&k, &id) == nil {
				ids[k] = id
			}
		}
		rows.Close()
	}
	resolve := func(key, ident string) string {
		if key != "" {
			return ids[key]
		}
		if ident == "" {
			return ""
		}
		scheme, value, ok := strings.Cut(ident, ":")
		if !ok {
			return ""
		}
		var id string
		var n int
		_ = tx.QueryRow(ctx, `SELECT min(i.asset_id::text),count(DISTINCT COALESCE(a.merged_into,a.id)) FROM inventory_identifiers i JOIN inventory_assets a ON a.id=i.asset_id
 WHERE i.scheme=$1 AND i.value=$2 AND i.trusted AND a.state<>'removed'`, scheme, normalize(scheme, value)).Scan(&id, &n)
		if n != 1 {
			return ""
		}
		return id
	}
	old := map[string]edgeRow{}
	rows, err := tx.Query(ctx, `SELECT id,from_id,to_id,type,via,origin,state,missed FROM inventory_edges WHERE source=$1`, source)
	if err != nil {
		return nil, false, err
	}
	for rows.Next() {
		var r edgeRow
		var from, to, typ, via, origin string
		if err := rows.Scan(&r.id, &from, &to, &typ, &via, &origin, &r.state, &r.missed); err != nil {
			rows.Close()
			return nil, false, err
		}
		old[from+"|"+to+"|"+typ+"|"+via+"|"+origin] = r
	}
	rows.Close()
	var events []event
	changed := false
	seen := map[string]bool{}
	for _, e := range edges {
		if !slices.Contains(EdgeTypes, e.Type) {
			continue
		}
		from, to := resolve(e.From, e.FromIdent), resolve(e.To, e.ToIdent)
		if from == "" || to == "" || from == to {
			continue
		}
		origin := e.Origin
		if origin == "" {
			origin = Discovered
		}
		conf := e.Confidence
		if conf <= 0 || conf > 1 {
			conf = 1
		}
		k := from + "|" + to + "|" + e.Type + "|" + e.Via + "|" + origin
		if seen[k] {
			continue
		}
		seen[k] = true
		evidence := e.Evidence
		if evidence == nil {
			evidence = map[string]any{}
		}
		if e.Rule != "" {
			evidence["rule"] = e.Rule
		}
		if r, ok := old[k]; ok {
			state := r.state
			if state == "stale" {
				state = "active"
			}
			if _, err := tx.Exec(ctx, `UPDATE inventory_edges SET missed=0,last_seen=now(),evidence=$2,label=$3,confidence=$4,state=$5 WHERE id=$1`, r.id, jsonOf(evidence), e.Label, conf, state); err != nil {
				return nil, false, err
			}
			continue
		}
		state := "active"
		if origin == Inferred {
			// Never suggest what is already known, confirmed or rejected.
			var known bool
			_ = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM inventory_edges WHERE from_id=$1 AND to_id=$2 AND type=$3 AND (state IN ('active','rejected')))`, from, to, e.Type).Scan(&known)
			if known {
				continue
			}
			state = "suggested"
		}
		id := platform.ID()
		tag, err := tx.Exec(ctx, `INSERT INTO inventory_edges(id,from_id,to_id,type,via,label,origin,source,evidence,confidence,state) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)
 ON CONFLICT(from_id,to_id,type,via,origin) DO NOTHING`, id, from, to, e.Type, e.Via, e.Label, origin, source, jsonOf(evidence), conf, state)
		if err != nil {
			return nil, false, err
		}
		if tag.RowsAffected() == 0 {
			continue
		}
		changed = true
		if state == "active" {
			if err := record(ctx, tx, from, actorKind(source), source, "edge-added", map[string]any{"type": e.Type, "to": to, "via": e.Via}, id); err != nil {
				return nil, false, err
			}
			events = append(events, event{"inventory.edge.added", map[string]any{"id": id, "from": from, "to": to, "type": e.Type}})
		}
	}
	for k, r := range old {
		if seen[k] || r.state == "rejected" {
			continue
		}
		parts := strings.Split(k, "|")
		if r.state == "suggested" || r.missed+1 >= 2 {
			if _, err := tx.Exec(ctx, `DELETE FROM inventory_edges WHERE id=$1`, r.id); err != nil {
				return nil, false, err
			}
			if r.state == "active" {
				if err := record(ctx, tx, parts[0], actorKind(source), source, "edge-removed", map[string]any{"type": parts[2], "to": parts[1], "via": parts[3]}, r.id); err != nil {
					return nil, false, err
				}
				events = append(events, event{"inventory.edge.removed", map[string]any{"id": r.id, "from": parts[0], "to": parts[1], "type": parts[2]}})
			}
			changed = true
			continue
		}
		if _, err := tx.Exec(ctx, `UPDATE inventory_edges SET missed=missed+1 WHERE id=$1`, r.id); err != nil {
			return nil, false, err
		}
	}
	return events, changed, nil
}

// Start collects every source on the active Core until ctx ends: each on
// its interval, and touched ones within seconds (§6.1). After each round
// it correlates identities and, once a day, sweeps history.
func (m *Module) Start(ctx context.Context) {
	go func() {
		due := map[string]time.Time{}
		var lastSweep time.Time
		timer := time.NewTimer(2 * time.Second)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-m.wake:
				// Coalesce bursts of touches.
				select {
				case <-ctx.Done():
					return
				case <-time.After(3 * time.Second):
				}
			case <-timer.C:
			}
			m.round(ctx, due)
			if time.Since(lastSweep) > 24*time.Hour {
				lastSweep = time.Now()
				m.sweep(ctx)
			}
			timer.Reset(30 * time.Second)
		}
	}()
}

// round collects the sources that are due or touched.
func (m *Module) round(ctx context.Context, due map[string]time.Time) {
	m.mu.Lock()
	touched := m.touched
	m.touched = map[string]bool{}
	m.mu.Unlock()
	every := time.Duration(m.settings(ctx).CollectSeconds) * time.Second
	ran := false
	for _, s := range m.sourceList() {
		if ctx.Err() != nil {
			return
		}
		interval := every
		if s.Interval > 0 {
			interval = s.Interval
		}
		if !touched[""] && !touched[s.Name] && time.Now().Before(due[s.Name]) {
			continue
		}
		due[s.Name] = time.Now().Add(interval)
		cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		if err := m.Collect(cctx, s); err != nil && ctx.Err() == nil && !strings.Contains(err.Error(), "closed pool") {
			slog.ErrorContext(ctx, "Inventory: collection failed", "source", s.Name, "error", err)
		}
		cancel()
		ran = true
	}
	if ran {
		if err := m.Correlate(ctx); err != nil && ctx.Err() == nil && !strings.Contains(err.Error(), "closed pool") {
			slog.ErrorContext(ctx, "Inventory: correlation failed", "error", err)
		}
		m.checkWarranties(ctx)
	}
}

// CollectAll runs every source once, then correlation (tests and
// "collect now").
func (m *Module) CollectAll(ctx context.Context) error {
	var errs []error
	for _, s := range m.sourceList() {
		if err := m.Collect(ctx, s); err != nil {
			errs = append(errs, errors.New(s.Name+": "+err.Error()))
		}
	}
	if err := m.Correlate(ctx); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// sweep deletes history older than the audit trail keeps (decision 12)
// and removed assets past the same age.
func (m *Module) sweep(ctx context.Context) {
	days := 0
	if m.AuditRetention != nil {
		days = m.AuditRetention(ctx)
	}
	if days <= 0 {
		return
	}
	_, _ = m.DB.Exec(ctx, `DELETE FROM inventory_changes WHERE at < now() - make_interval(days => $1)`, days)
	_, _ = m.DB.Exec(ctx, `DELETE FROM inventory_assets WHERE state='removed' AND source<>'manual' AND removed_at < now() - make_interval(days => $1)`, days)
}
