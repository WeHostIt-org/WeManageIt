package inventory

import (
	"context"
	"sort"
	"time"
)

// precedence chooses a merged asset's primary facet (§4.4): the agent's
// server, then a hypervisor guest, then a cloud instance, then the rest.
func precedence(kind, class string) int {
	switch {
	case kind == "server":
		return 1
	case kind == "proxmox-guest":
		return 2
	case class == "cloud.server":
		return 3
	case kind == "k8s-node":
		return 4
	}
	return 5
}

type facet struct {
	id, kind, class, source string
	firstSeen               time.Time
	mergedInto              string
}

type pairScore struct {
	strong, medium, weak int
	shared               []map[string]string
}

// pairKey orders two asset IDs.
func pairKey(a, b string) [2]string {
	if a > b {
		a, b = b, a
	}
	return [2]string{a, b}
}

// Correlate merges assets that are the same machine or thing, suggests
// weaker matches and flags conflicting claims (§4.4). Only trusted
// identifiers take part: a server that is not approved, or whose agent
// is revoked, can never claim another asset's identity.
func (m *Module) Correlate(ctx context.Context) error {
	facets := map[string]*facet{}
	rows, err := m.DB.Query(ctx, `SELECT id::text,kind,COALESCE(facts->>'class',''),source,first_seen,COALESCE(merged_into::text,'') FROM inventory_assets WHERE state<>'removed'`)
	if err != nil {
		return err
	}
	for rows.Next() {
		f := &facet{}
		if err := rows.Scan(&f.id, &f.kind, &f.class, &f.source, &f.firstSeen, &f.mergedInto); err != nil {
			rows.Close()
			return err
		}
		facets[f.id] = f
	}
	rows.Close()
	groups := map[[2]string][]string{}
	// Each asset's own claim: a pair shares an identifier only as strongly
	// as the weaker of its two claims (state an IaC run read claims a
	// cloud server's ID less strongly than the provider does).
	strength := map[[3]string]int{}
	rows, err = m.DB.Query(ctx, `SELECT i.asset_id::text,i.scheme,i.value,i.strength FROM inventory_identifiers i JOIN inventory_assets a ON a.id=i.asset_id
 WHERE i.trusted AND a.state<>'removed' AND i.scheme NOT IN ('cidr','vlan')`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id, scheme, value string
		var s int
		if rows.Scan(&id, &scheme, &value, &s) == nil {
			k := [2]string{scheme, value}
			groups[k] = append(groups[k], id)
			strength[[3]string{id, scheme, value}] = s
		}
	}
	rows.Close()
	scores := scorePairs(groups, strength)
	// Decisions people made stay: rejected pairs never merge, accepted
	// ones stay merged.
	decided := map[[2]string]string{}
	rows, err = m.DB.Query(ctx, `SELECT a::text,b::text,state,decided_by FROM inventory_matches`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var a, b, state, by string
		if rows.Scan(&a, &b, &state, &by) == nil {
			if state == "rejected" || (state == "accepted" && by != "automatic") {
				decided[pairKey(a, b)] = state
			}
		}
	}
	rows.Close()
	parent := map[string]string{}
	var find func(string) string
	find = func(x string) string {
		if p, ok := parent[x]; ok && p != x {
			r := find(p)
			parent[x] = r
			return r
		}
		return x
	}
	better := func(a, b string) bool {
		fa, fb := facets[a], facets[b]
		pa, pb := precedence(fa.kind, fa.class), precedence(fb.kind, fb.class)
		if pa != pb {
			return pa < pb
		}
		if !fa.firstSeen.Equal(fb.firstSeen) {
			return fa.firstSeen.Before(fb.firstSeen)
		}
		return a < b
	}
	union := func(a, b string) {
		ra, rb := find(a), find(b)
		if ra == rb {
			return
		}
		if better(ra, rb) {
			parent[rb] = ra
		} else {
			parent[ra] = rb
		}
	}
	type suggestion struct {
		pair     [2]string
		shared   []map[string]string
		conflict bool
	}
	var suggestions []suggestion
	pairs := make([][2]string, 0, len(scores))
	for p := range scores {
		pairs = append(pairs, p)
	}
	sort.Slice(pairs, func(i, j int) bool { return pairs[i][0]+pairs[i][1] < pairs[j][0]+pairs[j][1] })
	for _, p := range pairs {
		sc := scores[p]
		fa, fb := facets[p[0]], facets[p[1]]
		if fa == nil || fb == nil {
			continue
		}
		if decided[p] == "rejected" {
			continue
		}
		if decided[p] == "accepted" {
			union(p[0], p[1])
			continue
		}
		strongEnough := sc.strong >= 2 || (sc.strong >= 1 && sc.medium >= 2) || (sc.strong >= 1 && fa.kind != fb.kind && (fa.kind == "server" || fb.kind == "server" || fa.kind == "proxmox-guest" || fb.kind == "proxmox-guest"))
		switch {
		case sc.strong > 0 && fa.kind == fb.kind && fa.source == fb.source:
			// Two of the same kind claim one identity: a cloned machine, or
			// an agent claiming what is not its own. Nothing merges.
			suggestions = append(suggestions, suggestion{p, sc.shared, true})
		case strongEnough:
			union(p[0], p[1])
		case sc.strong > 0 || sc.medium > 0 || sc.weak >= 2:
			suggestions = append(suggestions, suggestion{p, sc.shared, false})
		}
	}
	// Manual merges of pairs with no shared identifier stay too.
	for p, state := range decided {
		if state == "accepted" && facets[p[0]] != nil && facets[p[1]] != nil {
			union(p[0], p[1])
		}
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	changed := false
	ids := make([]string, 0, len(facets))
	for id := range facets {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		f := facets[id]
		want := find(id)
		if want == id {
			want = ""
		}
		if f.mergedInto == want {
			continue
		}
		var target any
		if want != "" {
			target = want
		}
		if _, err := tx.Exec(ctx, `UPDATE inventory_assets SET merged_into=$2 WHERE id=$1`, id, target); err != nil {
			return err
		}
		changed = true
		if want != "" {
			if err := record(ctx, tx, id, "system", "correlation", "merged", map[string]any{"into": want}, ""); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO inventory_matches(id,a,b,identifiers,state,decided_by,decided_at) VALUES($1,$2,$3,$4,'accepted','automatic',now())
 ON CONFLICT(a,b) DO NOTHING`, newID(), pairKey(id, want)[0], pairKey(id, want)[1], jsonOf(scoresOf(scores, id, want))); err != nil {
				return err
			}
		} else {
			if err := record(ctx, tx, id, "system", "correlation", "split", map[string]any{"from": f.mergedInto}, ""); err != nil {
				return err
			}
		}
	}
	for _, s := range suggestions {
		if find(s.pair[0]) == find(s.pair[1]) {
			continue
		}
		if _, err := tx.Exec(ctx, `INSERT INTO inventory_matches(id,a,b,identifiers,conflict) VALUES($1,$2,$3,$4,$5)
 ON CONFLICT(a,b) DO UPDATE SET identifiers=EXCLUDED.identifiers,conflict=EXCLUDED.conflict WHERE inventory_matches.state='suggested'`,
			newID(), s.pair[0], s.pair[1], jsonOf(s.shared), s.conflict); err != nil {
			return err
		}
	}
	// Suggestions that no longer hold go.
	keep := make([]string, 0, len(suggestions))
	for _, s := range suggestions {
		keep = append(keep, s.pair[0]+"|"+s.pair[1])
	}
	if _, err := tx.Exec(ctx, `DELETE FROM inventory_matches WHERE state='suggested' AND NOT (a::text||'|'||b::text = ANY($1))`, keep); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	if changed {
		m.bump()
	}
	if m.Alert != nil {
		var conflicts int
		_ = m.DB.QueryRow(ctx, `SELECT count(*) FROM inventory_matches WHERE conflict AND state='suggested'`).Scan(&conflicts)
		if conflicts > 0 {
			m.Alert(ctx, "inventory.identity-conflict", "inventory.identity-conflict", "warning", "Inventory identity conflicts",
				itoa(conflicts)+" pairs of assets claim the same machine identity; review them under Inventory → Matches", false)
		} else {
			m.Alert(ctx, "inventory.identity-conflict", "inventory.identity-conflict", "warning", "", "", true)
		}
	}
	return nil
}

func scoresOf(scores map[[2]string]*pairScore, a, b string) []map[string]string {
	if s := scores[pairKey(a, b)]; s != nil {
		return s.shared
	}
	return []map[string]string{}
}

// scorePairs counts the identifiers each pair of assets shares, by the
// weaker of the two assets' claims to each.
func scorePairs(groups map[[2]string][]string, strength map[[3]string]int) map[[2]string]*pairScore {
	scores := map[[2]string]*pairScore{}
	for k, ids := range groups {
		if len(ids) < 2 || len(ids) > 20 {
			// A value shared by many assets (a NAT address, a default
			// hostname) identifies nothing.
			continue
		}
		for i := 0; i < len(ids); i++ {
			for j := i + 1; j < len(ids); j++ {
				if ids[i] == ids[j] {
					continue
				}
				p := pairKey(ids[i], ids[j])
				sc := scores[p]
				if sc == nil {
					sc = &pairScore{}
					scores[p] = sc
				}
				switch min(strength[[3]string{ids[i], k[0], k[1]}], strength[[3]string{ids[j], k[0], k[1]}]) {
				case 3:
					sc.strong++
				case 2:
					sc.medium++
				default:
					sc.weak++
				}
				sc.shared = append(sc.shared, map[string]string{"scheme": k[0], "value": k[1]})
			}
		}
	}
	return scores
}
