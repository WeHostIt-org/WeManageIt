package crowdsec

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"time"

	"wemanageit/internal/intrusion"
	"wemanageit/internal/platform"
)

// BlockPlace is where an address is blocked: a Server's Fail2ban jail or
// a CrowdSec decision on a Server or connection.
type BlockPlace struct {
	Engine        string `json:"engine"`
	EnvironmentID string `json:"environmentId,omitempty"`
	ConnectionID  string `json:"connectionId,omitempty"`
	Place         string `json:"place"`
	// Reason is the Fail2ban jail or the CrowdSec scenario.
	Reason string     `json:"reason"`
	Type   string     `json:"type"`
	Origin string     `json:"origin"`
	Until  *time.Time `json:"until"`
}

// Blocked is an address or range blocked somewhere in the fleet, by one
// engine or both.
type Blocked struct {
	Value   string       `json:"value"`
	Engines []string     `json:"engines"`
	Places  []BlockPlace `json:"places"`
	Since   time.Time    `json:"since"`
}

// Overview is the Intrusion Protection page: what Fail2ban and CrowdSec
// block across the fleet, the shared Never Ban list and recent history.
type Overview struct {
	Fail2ban bool      `json:"fail2ban"`
	Blocked  []Blocked `json:"blocked"`
	More     bool      `json:"more"`
	// Fail2banBlocked and CrowdSecBlocked count addresses per engine; Both
	// those blocked by both.
	Fail2banBlocked int      `json:"fail2banBlocked"`
	CrowdSecBlocked int      `json:"crowdsecBlocked"`
	Both            int      `json:"both"`
	NeverBan        []string `json:"neverBan"`
	NeverBanVersion int      `json:"neverBanVersion"`
	History         []Event  `json:"history"`
}

// overview reads what is blocked; community blocklists are left out, as
// they block thousands of addresses nobody here acted on.
func (m *Module) overview(ctx context.Context, u platform.User) (Overview, error) {
	o := Overview{Fail2ban: m.Fail2ban, Blocked: []Blocked{}, NeverBan: []string{}, History: []Event{}}
	byValue := map[string]*Blocked{}
	add := func(value string, since time.Time, p BlockPlace) {
		b := byValue[value]
		if b == nil {
			b = &Blocked{Value: value, Engines: []string{}, Places: []BlockPlace{}, Since: since}
			byValue[value] = b
		}
		b.Places = append(b.Places, p)
		if since.Before(b.Since) {
			b.Since = since
		}
		for _, e := range b.Engines {
			if e == p.Engine {
				return
			}
		}
		b.Engines = append(b.Engines, p.Engine)
	}
	seen := map[string]bool{}
	readable := func(env string) bool {
		if env == "" {
			return true
		}
		ok, known := seen[env]
		if !known {
			ok = m.visible(ctx, u, env)
			seen[env] = ok
		}
		return ok
	}
	rows, err := m.DB.Query(ctx, `SELECT COALESCE(d.environment_id::text,''),COALESCE(d.lapi_id::text,''),COALESCE(e.name,l.name,''),d.value,d.scenario,d.type,d.origin,d.until,d.first_seen
 FROM crowdsec_decisions d LEFT JOIN environments e ON e.id=d.environment_id LEFT JOIN crowdsec_lapis l ON l.id=d.lapi_id
 WHERE lower(d.origin) NOT IN ('capi','lists') AND NOT d.simulated ORDER BY d.first_seen DESC LIMIT 20000`)
	if err != nil {
		return o, err
	}
	for rows.Next() {
		var p BlockPlace
		var value string
		var since time.Time
		if rows.Scan(&p.EnvironmentID, &p.ConnectionID, &p.Place, &value, &p.Reason, &p.Type, &p.Origin, &p.Until, &since) == nil && readable(p.EnvironmentID) {
			p.Engine = "crowdsec"
			add(value, since, p)
		}
	}
	rows.Close()
	if m.Fail2ban {
		rows, err = m.DB.Query(ctx, `SELECT b.environment_id::text,e.name,host(b.address),b.jail,b.ends_at,COALESCE(b.banned_at,b.first_seen)
 FROM fail2ban_bans b JOIN environments e ON e.id=b.environment_id ORDER BY b.first_seen DESC LIMIT 20000`)
		if err != nil {
			return o, err
		}
		for rows.Next() {
			var p BlockPlace
			var value string
			var since time.Time
			if rows.Scan(&p.EnvironmentID, &p.Place, &value, &p.Reason, &p.Until, &since) == nil && readable(p.EnvironmentID) {
				p.Engine, p.Type, p.Origin = "fail2ban", "ban", "fail2ban"
				add(value, since, p)
			}
		}
		rows.Close()
	}
	for _, b := range byValue {
		sort.Strings(b.Engines)
		for _, e := range b.Engines {
			if e == "crowdsec" {
				o.CrowdSecBlocked++
			} else {
				o.Fail2banBlocked++
			}
		}
		if len(b.Engines) > 1 {
			o.Both++
		}
		o.Blocked = append(o.Blocked, *b)
	}
	// Blocked by both engines first, then in the most places, newest first.
	sort.Slice(o.Blocked, func(i, j int) bool {
		a, b := o.Blocked[i], o.Blocked[j]
		if len(a.Engines) != len(b.Engines) {
			return len(a.Engines) > len(b.Engines)
		}
		if len(a.Places) != len(b.Places) {
			return len(a.Places) > len(b.Places)
		}
		if !a.Since.Equal(b.Since) {
			return a.Since.After(b.Since)
		}
		return a.Value < b.Value
	})
	if len(o.Blocked) > 1000 {
		o.Blocked, o.More = o.Blocked[:1000], true
	}
	if m.NeverBan != nil {
		o.NeverBan, o.NeverBanVersion = m.NeverBan(ctx)
		if o.NeverBan == nil {
			o.NeverBan = []string{}
		}
	}
	history, err := m.readEvents(ctx, "", "", 0, 400)
	if err != nil {
		return o, err
	}
	for _, e := range history {
		o.History = append(o.History, e)
	}
	if m.Fail2ban {
		rows, err = m.DB.Query(ctx, `SELECT x.id,x.kind,host(x.address),x.jail,x.source,x.actor,x.at,x.environment_id::text,e.name FROM fail2ban_events x
 JOIN environments e ON e.id=x.environment_id ORDER BY x.id DESC LIMIT 400`)
		if err != nil {
			return o, err
		}
		for rows.Next() {
			var e Event
			var env string
			if rows.Scan(&e.ID, &e.Kind, &e.Value, &e.Scenario, &e.Origin, &e.Actor, &e.At, &env, &e.Place) == nil && readable(env) {
				e.Engine, e.Scope = "fail2ban", "ip"
				o.History = append(o.History, e)
			}
		}
		rows.Close()
	}
	sort.SliceStable(o.History, func(i, j int) bool { return o.History[i].At.After(o.History[j].At) })
	if len(o.History) > 200 {
		o.History = o.History[:200]
	}
	return o, nil
}

func (m *Module) intrusion(w http.ResponseWriter, r *http.Request) {
	o, err := m.overview(r.Context(), platform.CurrentUser(r))
	if err != nil {
		platform.Error(w, 500, "Could not read what is blocked")
		return
	}
	platform.JSON(w, 200, o)
}

// saveNeverBan changes the Never Ban list Fail2ban and CrowdSec share
// (administrators). Fail2ban keeps it and audits the change.
func (m *Module) saveNeverBan(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if m.SaveNeverBan == nil {
		platform.Error(w, 409, "The Never Ban list is not available in this edition")
		return
	}
	var in struct {
		NeverBan []string `json:"neverBan"`
		Version  int      `json:"version"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&in); err != nil || in.NeverBan == nil {
		platform.Error(w, 400, "Invalid Never Ban list")
		return
	}
	version, err := m.SaveNeverBan(r.Context(), r, in.NeverBan, in.Version)
	if err != nil {
		if errors.Is(err, intrusion.ErrStale) {
			platform.Error(w, 409, err.Error())
			return
		}
		platform.Error(w, 400, err.Error())
		return
	}
	list, _ := m.NeverBan(r.Context())
	platform.JSON(w, 200, map[string]any{"neverBan": list, "version": version})
}
