package compliance

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"time"

	"wemanageit/internal/platform"
)

// FindingHit is a finding as Search lists it (in:findings).
type FindingHit struct {
	ID, Check, Asset, AssetName, Environment string
	Severity, State, Title                   string
	At                                       time.Time
}

// SearchFindings finds findings whose title, check or asset has every
// word, last seen within [from, to] and before the cursor (newest first),
// that the person making r may read.
func (m *Module) SearchFindings(r *http.Request, words []string, from, to, beforeAt time.Time, beforeID string, limit int) ([]FindingHit, error) {
	if u := platform.CurrentUser(r); !slices.Contains([]string{"viewer", "operator", "admin"}, u.Role) {
		return nil, nil
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	args := []any{from, to}
	where := "last_seen BETWEEN $1 AND $2"
	for _, w := range words {
		args = append(args, w)
		where += " AND to_tsvector('simple',title||' '||check_id||' '||asset) @@ plainto_tsquery('simple',$" + strconv.Itoa(len(args)) + ")"
	}
	if !beforeAt.IsZero() {
		args = append(args, beforeAt, beforeID)
		where += " AND (last_seen,id::text) < ($" + strconv.Itoa(len(args)-1) + ",$" + strconv.Itoa(len(args)) + ")"
	}
	// Visibility is checked per row: read a few pages' worth.
	args = append(args, limit*4)
	rows, err := m.DB.Query(r.Context(), `SELECT id::text,check_id,asset,COALESCE(environment_id::text,''),severity,state,title,last_seen FROM compliance_findings
 WHERE `+where+` ORDER BY last_seen DESC,id::text DESC LIMIT $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	reach := reachOf(r)
	out := []FindingHit{}
	for rows.Next() && len(out) < limit {
		var h FindingHit
		if err := rows.Scan(&h.ID, &h.Check, &h.Asset, &h.Environment, &h.Severity, &h.State, &h.Title, &h.At); err != nil {
			return nil, err
		}
		if visible(reach, h.Asset, h.Environment) {
			out = append(out, h)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		out[i].AssetName = m.describe(r.Context(), out[i].Asset).Name
	}
	return out, nil
}

// Flags reports which assets have open drift and which open findings, by
// asset key, for Search's is:drifted and has:finding.
func (m *Module) Flags(ctx context.Context, keys []string) (drifted, findings map[string]bool) {
	drifted, findings = map[string]bool{}, map[string]bool{}
	if len(keys) == 0 {
		return
	}
	read := func(q string, into map[string]bool) {
		rows, err := m.DB.Query(ctx, q, keys)
		if err != nil {
			return
		}
		defer rows.Close()
		for rows.Next() {
			var k string
			if rows.Scan(&k) == nil {
				into[k] = true
			}
		}
	}
	read(`SELECT DISTINCT asset FROM compliance_drift WHERE asset=ANY($1) AND resolved_at IS NULL`, drifted)
	read(`SELECT DISTINCT asset FROM compliance_findings WHERE asset=ANY($1) AND state='open'`, findings)
	return
}
