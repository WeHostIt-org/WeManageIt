package changes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/live"
	"wemanageit/internal/modules/search"
	"wemanageit/internal/platform"
)

// AlertType is the alert type of overrides and freezes that start.
const AlertType = alerts.ChangeFreeze

// OverrideInput opens an emergency override of freezes on now.
type OverrideInput struct {
	// FreezeIDs are the freezes to lift; empty is every freeze on now
	// that allows overrides and overlaps Scope.
	FreezeIDs []string `json:"freezeIds"`
	Scope     Scope    `json:"scope"`
	Classes   []string `json:"classes"`
	Minutes   int      `json:"minutes"`
	Reason    string   `json:"reason"`
	// Incident is an incident ID or number.
	Incident string `json:"incident"`
}

const overrideColumns = `o.id::text,o.number,o.freeze_ids::text[],ARRAY(SELECT f.title FROM change_freezes f WHERE f.id=ANY(o.freeze_ids) ORDER BY f.title),o.scope,o.classes,o.reason,
 COALESCE(o.incident_id::text,''),o.actor_id::text,o.actor,o.starts_at,o.ends_at,o.revoked_at,o.revoked_by,(SELECT count(*) FROM change_events e WHERE e.override_id=o.id)`

func scanOverride(row pgx.Row, now time.Time) (Override, error) {
	var o Override
	var scope []byte
	err := row.Scan(&o.ID, &o.Number, &o.FreezeIDs, &o.Freezes, &scope, &o.Classes, &o.Reason, &o.IncidentID, &o.actorID, &o.Actor, &o.StartsAt, &o.EndsAt, &o.RevokedAt, &o.RevokedBy, &o.Changes)
	_ = json.Unmarshal(scope, &o.Scope)
	if o.Classes == nil {
		o.Classes = []string{}
	}
	f := Freeze{Scope: o.Scope}
	f.normalize()
	o.Scope = f.Scope
	o.Active = o.RevokedAt == nil && !o.StartsAt.After(now) && o.EndsAt.After(now)
	return o, err
}

func (m *Module) listOverrides(w http.ResponseWriter, r *http.Request) {
	now := m.now()
	rows, err := m.DB.Query(r.Context(), `SELECT `+overrideColumns+` FROM change_overrides o WHERE ($1<>'true' OR (o.revoked_at IS NULL AND o.ends_at>now())) ORDER BY o.starts_at DESC LIMIT 500`, r.URL.Query().Get("active"))
	if err != nil {
		platform.Error(w, 500, "Could not load overrides")
		return
	}
	defer rows.Close()
	out := []Override{}
	for rows.Next() {
		o, err := scanOverride(rows, now)
		if err != nil {
			platform.Error(w, 500, "Could not load overrides")
			return
		}
		out = append(out, o)
	}
	platform.JSON(w, 200, out)
}

// IncidentLookup finds an incident by ID or number, returning its ID.
type IncidentLookup func(ctx context.Context, ref string) (id string, ok bool)

func (m *Module) createOverride(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	u := platform.CurrentUser(r)
	var in OverrideInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Reason = search.RedactText(strings.TrimSpace(in.Reason))
	if len([]rune(in.Reason)) < 10 || len(in.Reason) > 2000 {
		platform.Error(w, 400, "Give the reason for the override (10 to 2000 characters)")
		return
	}
	scopeCheck := Freeze{Title: "x", Scope: in.Scope, Classes: in.Classes, AppliesTo: "all", Mode: "block", Deferred: "wait", Schedule: defaults().Schedule}
	scopeCheck.Schedule.Strategy = "manual"
	if err := scopeCheck.validate(); err != nil {
		platform.Error(w, 400, strings.Replace(err.Error(), "the freeze", "the override", 1))
		return
	}
	in.Scope, in.Classes = scopeCheck.Scope, scopeCheck.Classes
	now := m.now()
	active, err := m.Active(ctx, now)
	if err != nil {
		platform.Error(w, 500, "Could not load freeze windows")
		return
	}
	var lifted []Freeze
	for _, f := range active {
		if f.Mode == "warn" || (len(in.FreezeIDs) > 0 && !slices.Contains(in.FreezeIDs, f.ID)) {
			continue
		}
		if len(in.FreezeIDs) == 0 && !scopesOverlap(f.Scope, in.Scope) {
			continue
		}
		if !f.Override.Allowed {
			platform.Error(w, 409, "Freeze "+f.Title+" does not allow overrides; a change manager can change or disable it")
			return
		}
		lifted = append(lifted, f)
	}
	if len(lifted) == 0 {
		platform.Error(w, 409, "No freeze that blocks changes covers this now")
		return
	}
	limit, needIncident := 7*24*60, false
	for _, f := range lifted {
		limit = min(limit, f.Override.MaxMinutes)
		needIncident = needIncident || f.Override.RequireIncident
	}
	if in.Minutes <= 0 {
		in.Minutes = min(60, limit)
	}
	if in.Minutes > limit {
		platform.Error(w, 400, fmt.Sprintf("These freezes allow overrides of at most %d minutes", limit))
		return
	}
	var incident any
	if in.Incident != "" {
		id, ok := "", false
		if m.Incident != nil {
			id, ok = m.Incident(ctx, in.Incident)
		}
		if !ok {
			platform.Error(w, 400, "Incident not found")
			return
		}
		incident = id
	} else if needIncident {
		platform.Error(w, 400, "Name the incident this override is for")
		return
	}
	ids, titles := []string{}, []string{}
	for _, f := range lifted {
		ids, titles = append(ids, f.ID), append(titles, f.Title)
	}
	o := Override{ID: platform.ID(), FreezeIDs: ids, Freezes: titles, Scope: in.Scope, Classes: in.Classes, Reason: in.Reason, Actor: actorName(u), StartsAt: now, EndsAt: now.Add(time.Duration(in.Minutes) * time.Minute), Active: true}
	scope, _ := json.Marshal(o.Scope)
	err = m.write(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO change_overrides(id,freeze_ids,scope,classes,reason,incident_id,actor_id,actor,starts_at,ends_at) VALUES($1,$2::uuid[],$3,$4,$5,$6,$7,$8,$9,$10) RETURNING number`,
			o.ID, ids, scope, o.Classes, o.Reason, incident, u.ID, o.Actor, o.StartsAt, o.EndsAt).Scan(&o.Number); err != nil {
			return err
		}
		if err := platform.AuditTx(ctx, tx, r, "change.override.open", o.ID, "success", nil, map[string]any{"freezes": titles, "minutes": in.Minutes, "reason": o.Reason, "scope": o.Scope, "incident": in.Incident}); err != nil {
			return err
		}
		return live.Publish(ctx, tx, "/changes")
	})
	if err != nil {
		platform.Error(w, 500, "Could not open the override")
		return
	}
	if incident != nil {
		o.IncidentID = incident.(string)
		if m.IncidentEvent != nil {
			m.IncidentEvent(ctx, o.IncidentID, u, fmt.Sprintf("Override OVR-%d of change freeze %s until %s: %s", o.Number, strings.Join(titles, ", "), o.EndsAt.UTC().Format("15:04 MST"), o.Reason))
		}
	}
	if m.Raise != nil {
		_ = m.Raise(context.WithoutCancel(ctx), alerts.Event{Key: "change-override:" + o.ID, Type: AlertType, Level: "warning", ResourceKind: "override", ResourceID: o.ID,
			ResourceName: fmt.Sprintf("OVR-%d", o.Number), Title: "Change freeze overridden: " + strings.Join(titles, ", "),
			Message: fmt.Sprintf("%s overrode change freeze %s until %s. Reason: %s", o.Actor, strings.Join(titles, ", "), o.EndsAt.UTC().Format("2 Jan 15:04 MST"), o.Reason)})
	}
	platform.JSON(w, 201, o)
}

// scopesOverlap reports whether two scopes may cover the same thing.
func scopesOverlap(a, b Scope) bool {
	if a.Everything || b.Everything {
		return true
	}
	return overlap(a.Servers, b.Servers) || overlap(a.Stacks, b.Stacks) || overlap(a.Tags, b.Tags) || overlap(a.Environments, b.Environments) ||
		// A Stack or Server named by one may sit under a tag of the other;
		// the gate decides exactly, so an override may name either.
		len(a.Tags)+len(a.Environments)+len(b.Tags)+len(b.Environments) > 0
}

func (m *Module) revokeOverride(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ctx := r.Context()
	u := platform.CurrentUser(r)
	id := r.PathValue("id")
	gone := false
	err := m.write(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE change_overrides SET revoked_at=now(),revoked_by=$2 WHERE id::text=$1 AND revoked_at IS NULL AND ends_at>now()`, id, actorName(u))
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			gone = true
			return errors.New("gone")
		}
		if err := platform.AuditTx(ctx, tx, r, "change.override.revoke", id, "success", nil, nil); err != nil {
			return err
		}
		return live.Publish(ctx, tx, "/changes")
	})
	if gone {
		platform.Error(w, 409, "The override has already ended")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not revoke the override")
		return
	}
	if m.Resolve != nil {
		_ = m.Resolve(context.WithoutCancel(ctx), "change-override:"+id, "Revoked by "+actorName(u))
	}
	o, err := scanOverride(m.DB.QueryRow(ctx, `SELECT `+overrideColumns+` FROM change_overrides o WHERE o.id::text=$1`, id), m.now())
	if err != nil {
		platform.Error(w, 500, "Could not load the override")
		return
	}
	platform.JSON(w, 200, o)
}
