// Package readiness scores how ready each service of the catalog is for
// production (docs/READINESS.md): built-in and custom checks with weights,
// levels the operator names, exemptions that expire, and optional rules
// that ask the services of a tier to reach a level.
package readiness

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// RightManage changes settings, exemptions, custom checks and rules.
// Reading follows the inventory: a person sees the services they may see
// there.
const RightManage = "readiness.manage"

// Viewer is what one person may see.
type Viewer struct {
	Service func(id string) bool
	// Source reports whether they may read what a built-in check reads;
	// nil allows every check.
	Source func(check string) bool
	// Everything reports that no Server is kept from them. Only such a
	// person asks about the parts of services: the answers would tell
	// others about parts they may not see.
	Everything bool
}

// asks says why a person may not ask a query, or "".
func (v Viewer) asks(q *Query) string {
	if q != nil && q.Of == "parts" && !v.Everything {
		return "Only someone who may see every Server asks what services are made of"
	}
	return ""
}

// Module is Readiness.
type Module struct {
	DB *pgxpool.Pool
	// Gather collects the facts of every service, as the system.
	Gather func(ctx context.Context) (Collected, error)
	// Viewer is what a person may see; without it only administrators see
	// anything.
	Viewer   func(ctx context.Context, u platform.User) Viewer
	HasRight func(ctx context.Context, userID, right string) bool
	// StartFlow runs a Flow as a person who is still an active
	// administrator, and FlowAnswer reads how the run ended. FlowName
	// finds a Flow. Nil where Flows are not served.
	StartFlow  func(ctx context.Context, userID, flowID string, input map[string]any) (string, error)
	FlowAnswer func(ctx context.Context, run string) (done bool, result json.RawMessage, err error)
	FlowName   func(ctx context.Context, id string) (string, bool)
	Raise      func(ctx context.Context, e alerts.Event) error
	Resolve    func(ctx context.Context, key, message string) error
	OpenAlerts func(ctx context.Context, prefix string) ([]string, error)
	Publish    func(ctx context.Context, path string)

	now        func() time.Time
	collecting sync.Mutex
	wake       chan struct{}
}

// New prepares Readiness's tables.
func New(ctx context.Context, db *pgxpool.Pool) (*Module, error) {
	if err := migrate(ctx, db); err != nil {
		return nil, err
	}
	return &Module{DB: db, now: time.Now, wake: make(chan struct{}, 1)}, nil
}

// Register adds Readiness's routes.
func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/readiness/overview", m.overview)
	mux.HandleFunc("GET /api/readiness/services", m.services)
	mux.HandleFunc("GET /api/readiness/services/{id}", m.service)
	mux.HandleFunc("GET /api/readiness/export", m.export)
	mux.HandleFunc("POST /api/readiness/evaluate", m.manage(m.evaluate))
	mux.HandleFunc("GET /api/readiness/checks", m.listChecks)
	mux.HandleFunc("POST /api/readiness/checks", m.manage(noAI(m.saveCheck)))
	mux.HandleFunc("POST /api/readiness/checks/preview", m.manage(m.previewCheck))
	mux.HandleFunc("PUT /api/readiness/checks/{id}", m.manage(noAI(m.saveCheck)))
	mux.HandleFunc("DELETE /api/readiness/checks/{id}", m.manage(noAI(m.deleteCheck)))
	mux.HandleFunc("GET /api/readiness/exemptions", m.listExemptions)
	mux.HandleFunc("POST /api/readiness/exemptions", m.manage(noAI(m.createExemption)))
	mux.HandleFunc("DELETE /api/readiness/exemptions/{id}", m.manage(noAI(m.endExemption)))
	mux.HandleFunc("GET /api/readiness/rules", m.manage(m.listRules))
	mux.HandleFunc("POST /api/readiness/rules", m.manage(noAI(m.saveRule)))
	mux.HandleFunc("PUT /api/readiness/rules/{id}", m.manage(noAI(m.saveRule)))
	mux.HandleFunc("DELETE /api/readiness/rules/{id}", m.manage(noAI(m.deleteRule)))
	mux.HandleFunc("GET /api/readiness/settings", m.manage(m.getSettings))
	mux.HandleFunc("PUT /api/readiness/settings", m.manage(noAI(m.putSettings)))
}

// noAI keeps AI principals from changing what counts as ready.
func noAI(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ai := platform.AIPrincipalFrom(r.Context()); ai {
			platform.Error(w, 403, "AI cannot change readiness settings, exemptions, checks or rules")
			return
		}
		h(w, r)
	}
}

// person is the request's person with their own role: a right that raised
// the request does not count.
func person(r *http.Request) platform.User {
	u := platform.CurrentUser(r)
	if d, ok := platform.DelegationFrom(r.Context()); ok {
		u.Role = d.Role
	}
	return u
}

func (m *Module) may(r *http.Request) bool {
	u := person(r)
	return u.Role == "admin" || m.HasRight != nil && m.HasRight(r.Context(), u.ID, RightManage)
}

func (m *Module) manage(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !m.may(r) {
			platform.Error(w, 403, "This needs the right to manage readiness")
			return
		}
		h(w, r)
	}
}

func (m *Module) viewer(r *http.Request) Viewer {
	u := person(r)
	v := Viewer{Service: func(string) bool { return u.Role == "admin" }, Everything: u.Role == "admin"}
	if m.Viewer != nil {
		v = m.Viewer(r.Context(), u)
	}
	if v.Source == nil {
		v.Source = func(string) bool { return true }
	}
	return v
}

// hide takes out of a card what its viewer may not read. The score counts
// every check, so it reads the same for everyone.
func (v Viewer) hide(c Card) Card {
	for i := range c.Checks {
		x := &c.Checks[i]
		if !v.Source(x.Key) {
			x.State, x.Detail, x.Fix, x.Link, x.Exemption = Hidden, "You may not read what this check reads", "", "", nil
		}
	}
	if c.Next != nil {
		n := *c.Next
		n.Checks = v.keep(n.Checks)
		c.Next = &n
	}
	return c
}

func (v Viewer) keep(keys []string) []string {
	out := []string{}
	for _, k := range keys {
		if v.Source(k) {
			out = append(out, k)
		}
	}
	return out
}

// view loads the cards the request's person may see, by name.
func (m *Module) view(r *http.Request) (*state, Viewer, []Card, error) {
	v := m.viewer(r)
	s, err := m.load(r.Context())
	if err != nil {
		return nil, v, nil, err
	}
	now := m.now()
	out := []Card{}
	for _, f := range s.facts {
		if v.Service(f.ID) {
			out = append(out, v.hide(s.card(f, now)))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
		return a < b || a == b && out[i].ID < out[j].ID
	})
	return s, v, out, nil
}

func audit(m *Module, r *http.Request, action, resource string, details any) {
	_ = platform.WriteAudit(context.WithoutCancel(r.Context()), m.DB, platform.Entry(r, action, resource, "success", details))
}

func (m *Module) changed(r *http.Request) {
	if m.Publish != nil {
		m.Publish(r.Context(), "/readiness")
	}
}

// Evaluated says when an evaluation finished.
type Evaluated struct {
	EvaluatedAt time.Time `json:"evaluatedAt"`
}

func (m *Module) evaluate(w http.ResponseWriter, r *http.Request) {
	// Saving something starts an evaluation too: wait for that one, then
	// evaluate what is true now.
	for deadline := time.Now().Add(30 * time.Second); !m.collecting.TryLock(); {
		if time.Now().After(deadline) || r.Context().Err() != nil {
			platform.Error(w, 409, "An evaluation is already running")
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	defer m.collecting.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	if err := m.run(ctx); err != nil {
		platform.Error(w, 500, "Could not evaluate")
		return
	}
	audit(m, r, "readiness.evaluate", "readiness", nil)
	platform.JSON(w, 200, Evaluated{EvaluatedAt: m.now()})
}

func (m *Module) getSettings(w http.ResponseWriter, r *http.Request) {
	s, err := m.settings(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the settings")
		return
	}
	platform.JSON(w, 200, s)
}

func conflict(w http.ResponseWriter) {
	platform.Error(w, 409, "Someone else changed this; reload and try again")
}

func (m *Module) putSettings(w http.ResponseWriter, r *http.Request) {
	var in Settings
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	old, err := m.settings(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not load the settings")
		return
	}
	custom, err := m.checks(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not load the checks")
		return
	}
	known := []string{}
	for _, c := range custom {
		known = append(known, c.Key())
	}
	if err := in.valid(known); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	rules, err := m.rules(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not load the rules")
		return
	}
	for _, x := range rules {
		if in.rank(x.LevelID) == 0 {
			platform.Error(w, 409, "The rule \""+x.Name+"\" asks for a level these settings remove. Change the rule first.")
			return
		}
	}
	version := in.Version
	in.Version, in.UpdatedBy, in.UpdatedAt = 0, "", time.Time{}
	raw, err := json.Marshal(in)
	if err != nil {
		platform.Error(w, 500, "Could not save the settings")
		return
	}
	who := platform.CurrentUser(r).Username
	var tag pgconn.CommandTag
	if old.Version == 0 {
		tag, err = m.DB.Exec(ctx, `INSERT INTO readiness_settings(spec,updated_by) SELECT $1,$2 WHERE $3=0 ON CONFLICT DO NOTHING`, raw, who, version)
	} else {
		tag, err = m.DB.Exec(ctx, `UPDATE readiness_settings SET spec=$1,updated_by=$2,updated_at=now(),version=version+1 WHERE version=$3 AND tenant_id=$4`, raw, who, version, int64(tenant.Of(ctx)))
	}
	if err != nil {
		platform.Error(w, 500, "Could not save the settings")
		return
	}
	if tag.RowsAffected() == 0 {
		conflict(w)
		return
	}
	audit(m, r, "readiness.settings.update", "readiness", in)
	m.changed(r)
	m.soon()
	m.getSettings(w, r)
}

// CheckInfo describes a check to anyone who may read Readiness.
type CheckInfo struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Group       string `json:"group"`
	Description string `json:"description"`
	Weight      int    `json:"weight"`
	// DefaultWeight is a built-in check's own weight.
	DefaultWeight int  `json:"defaultWeight"`
	Custom        bool `json:"custom"`
}

// Catalog is what a scorecard is made of. Custom holds the custom checks in
// full, for people who manage them; Fields and Comparisons are what an
// inventory check may ask.
type Catalog struct {
	Checks      []CheckInfo `json:"checks"`
	Levels      []Level     `json:"levels"`
	Manage      bool        `json:"manage"`
	Custom      []Check     `json:"custom"`
	Fields      []string    `json:"fields"`
	Comparisons []string    `json:"comparisons"`
	Flows       bool        `json:"flows"`
}

func (m *Module) listChecks(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	s, err := m.settings(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not load the settings")
		return
	}
	custom, err := m.checks(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not load the checks")
		return
	}
	out := []CheckInfo{}
	for _, b := range Built {
		out = append(out, CheckInfo{Key: b.Key, Name: b.Name, Group: b.Group, Description: b.Description, Weight: s.weight(b.Key), DefaultWeight: b.Weight})
	}
	for _, c := range custom {
		if c.Enabled {
			out = append(out, CheckInfo{Key: c.Key(), Name: c.Name, Group: "Custom", Description: c.Description, Weight: c.Weight, DefaultWeight: c.Weight, Custom: true})
		}
	}
	res := Catalog{Checks: out, Levels: s.Levels, Manage: m.may(r), Custom: []Check{}, Fields: Fields, Comparisons: Ops, Flows: m.StartFlow != nil}
	if res.Manage {
		for i := range custom {
			if custom[i].FlowID != "" && m.FlowName != nil {
				custom[i].FlowName, _ = m.FlowName(ctx, custom[i].FlowID)
			}
		}
		res.Custom = custom
	}
	platform.JSON(w, 200, res)
}

func (m *Module) saveCheck(w http.ResponseWriter, r *http.Request) {
	var in Check
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	if err := in.valid(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if why := m.viewer(r).asks(in.Query); why != "" {
		platform.Error(w, 403, why)
		return
	}
	id := r.PathValue("id")
	if id != "" {
		var kind string
		if err := m.DB.QueryRow(ctx, `SELECT kind FROM readiness_checks WHERE id::text=$1`, id).Scan(&kind); err != nil {
			platform.Error(w, 404, "Check not found")
			return
		}
		if kind == KindFlow && person(r).Role != "admin" {
			platform.Error(w, 403, "Only an administrator changes a check that runs a Flow")
			return
		}
	}
	if in.Kind == KindFlow {
		// The Flow runs with this person's rights from now on, and Flows are
		// run by administrators.
		if person(r).Role != "admin" {
			platform.Error(w, 403, "Only an administrator saves a check that runs a Flow")
			return
		}
		if m.StartFlow == nil || m.FlowName == nil {
			platform.Error(w, 400, "Flows are not available in this edition")
			return
		}
		if _, ok := m.FlowName(ctx, in.FlowID); !ok {
			platform.Error(w, 400, "Flow not found")
			return
		}
	}
	raw, err := json.Marshal(checkSpec{Description: in.Description, Fix: in.Fix, Link: in.Link, Query: in.Query, FlowID: in.FlowID, EveryHours: in.EveryHours})
	if err != nil {
		platform.Error(w, 500, "Could not save the check")
		return
	}
	status, action := 200, "readiness.check.update"
	var tag pgconn.CommandTag
	if id == "" {
		id, status, action = platform.ID(), 201, "readiness.check.create"
		var n int
		if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM readiness_checks`).Scan(&n); err != nil || n >= 100 {
			platform.Error(w, 409, "Keep at most 100 custom checks")
			return
		}
		tag, err = m.DB.Exec(ctx, `INSERT INTO readiness_checks(id,name,kind,spec,weight,enabled,run_as,updated_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`,
			id, in.Name, in.Kind, raw, in.Weight, in.Enabled, u.ID, u.Username)
	} else {
		tag, err = m.DB.Exec(ctx, `UPDATE readiness_checks SET name=$2,kind=$3,spec=$4,weight=$5,enabled=$6,run_as=$7,updated_by=$8,updated_at=now(),version=version+1,
 run_id='',run_at=NULL,error='',answers=CASE WHEN spec->'query' IS DISTINCT FROM $4::jsonb->'query' OR spec->'flowId' IS DISTINCT FROM $4::jsonb->'flowId' THEN '{}'::jsonb ELSE answers END,
 answered_at=CASE WHEN spec->'query' IS DISTINCT FROM $4::jsonb->'query' OR spec->'flowId' IS DISTINCT FROM $4::jsonb->'flowId' THEN NULL ELSE answered_at END
 WHERE id::text=$1 AND version=$9`, id, in.Name, in.Kind, raw, in.Weight, in.Enabled, u.ID, u.Username, in.Version)
	}
	if err != nil {
		if duplicate(err) {
			platform.Error(w, 409, "A check with this name exists")
			return
		}
		platform.Error(w, 500, "Could not save the check")
		return
	}
	if tag.RowsAffected() == 0 {
		conflict(w)
		return
	}
	audit(m, r, action, id, map[string]any{"name": in.Name, "kind": in.Kind, "weight": in.Weight, "enabled": in.Enabled, "query": in.Query, "flowId": in.FlowID})
	m.changed(r)
	m.soon()
	list, err := m.checks(ctx)
	if err == nil {
		for _, c := range list {
			if c.ID == id {
				platform.JSON(w, status, c)
				return
			}
		}
	}
	platform.Error(w, 500, "Could not load the check")
}

func duplicate(err error) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == "23505"
}

func (m *Module) deleteCheck(w http.ResponseWriter, r *http.Request) {
	ctx, id := r.Context(), r.PathValue("id")
	s, err := m.settings(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not load the settings")
		return
	}
	for _, l := range s.Levels {
		for _, k := range l.Required {
			if k == "custom:"+id {
				platform.Error(w, 409, "The level "+l.Name+" requires this check. Change the level first.")
				return
			}
		}
	}
	var name string
	err = m.DB.QueryRow(ctx, `DELETE FROM readiness_checks WHERE id::text=$1 RETURNING name`, id).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Check not found")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not delete the check")
		return
	}
	audit(m, r, "readiness.check.delete", id, map[string]any{"name": name})
	m.changed(r)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// Preview is what an inventory check would answer now for one service.
type Preview struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Answer
}

// PreviewInput and PreviewResult are a preview's question and answers.
type PreviewInput struct {
	Query *Query `json:"query"`
}

type PreviewResult struct {
	Services []Preview `json:"services"`
}

// previewCheck asks an inventory check of the services the person may see,
// without saving it.
func (m *Module) previewCheck(w http.ResponseWriter, r *http.Request) {
	var in PreviewInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Query == nil {
		platform.Error(w, 400, "Say what the check asks of the inventory")
		return
	}
	if err := in.Query.valid(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	v := m.viewer(r)
	if why := v.asks(in.Query); why != "" {
		platform.Error(w, 403, why)
		return
	}
	out := []Preview{}
	if m.Gather != nil {
		got, err := m.Gather(r.Context())
		if err != nil {
			platform.Error(w, 500, "Could not read the inventory")
			return
		}
		for _, s := range got.Services {
			if v.Service(s.Facts.ID) {
				out = append(out, Preview{s.Facts.ID, s.Facts.Name, in.Query.Ask(s.Asset, s.Parts)})
			}
		}
	}
	platform.JSON(w, 200, PreviewResult{Services: out})
}

func (m *Module) listExemptions(w http.ResponseWriter, r *http.Request) {
	s, v, _, err := m.view(r)
	if err != nil {
		platform.Error(w, 500, "Could not load the exemptions")
		return
	}
	list, err := m.exemptions(r.Context(), r.URL.Query().Get("serviceId"))
	if err != nil {
		platform.Error(w, 500, "Could not load the exemptions")
		return
	}
	names := map[string]string{}
	for _, f := range s.facts {
		names[f.ID] = f.Name
	}
	state := r.URL.Query().Get("state")
	out := []Exemption{}
	for _, e := range list {
		if !v.Service(e.ServiceID) || !v.Source(e.Check) || state != "" && e.State != state || names[e.ServiceID] == "" {
			continue
		}
		e.Service, e.CheckName = names[e.ServiceID], s.checkName(e.Check)
		out = append(out, e)
	}
	platform.JSON(w, 200, out)
}

// ExemptionInput takes a service out of a check.
type ExemptionInput struct {
	ServiceID string    `json:"serviceId"`
	Check     string    `json:"check"`
	Reason    string    `json:"reason"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// maxExemption is the longest an exemption lasts; it can be renewed.
const maxExemption = 366 * day

func (m *Module) createExemption(w http.ResponseWriter, r *http.Request) {
	var in ExemptionInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	s, v, cards, err := m.view(r)
	if err != nil {
		platform.Error(w, 500, "Could not load the service")
		return
	}
	var card *Card
	for i := range cards {
		if cards[i].ID == in.ServiceID {
			card = &cards[i]
		}
	}
	if card == nil {
		platform.Error(w, 404, "Service not found")
		return
	}
	known := false
	for _, x := range card.Checks {
		known = known || x.Key == in.Check
	}
	if !known {
		platform.Error(w, 400, "Unknown check")
		return
	}
	if !v.Source(in.Check) {
		platform.Error(w, 403, "You may not read what this check reads")
		return
	}
	reason, err := text("A reason", in.Reason, 1, 1000)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	now := m.now()
	if !in.ExpiresAt.After(now) || in.ExpiresAt.After(now.Add(maxExemption)) {
		platform.Error(w, 400, "An exemption ends within a year, on a day to come")
		return
	}
	who := platform.CurrentUser(r).Username
	e := Exemption{ID: platform.ID(), ServiceID: in.ServiceID, Service: card.Name, Check: in.Check, CheckName: s.checkName(in.Check), Reason: reason, ExpiresAt: in.ExpiresAt.UTC(), CreatedBy: who, CreatedAt: now}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE readiness_exemptions SET ended_at=LEAST(now(),expires_at),ended_by=CASE WHEN expires_at<=now() THEN '' ELSE $3 END WHERE service_id::text=$1 AND check_key=$2 AND ended_at IS NULL`, e.ServiceID, e.Check, who); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO readiness_exemptions(id,service_id,check_key,reason,expires_at,created_by,created_at) VALUES($1,$2,$3,$4,$5,$6,$7)`,
			e.ID, e.ServiceID, e.Check, e.Reason, e.ExpiresAt, e.CreatedBy, e.CreatedAt)
		return err
	})
	if err != nil {
		if duplicate(err) {
			conflict(w)
			return
		}
		platform.Error(w, 500, "Could not save the exemption")
		return
	}
	audit(m, r, "readiness.exemption.create", e.ServiceID, map[string]any{"exemption": e.ID, "check": e.Check, "reason": e.Reason, "expiresAt": e.ExpiresAt})
	m.changed(r)
	e.stamp(now)
	platform.JSON(w, 201, e)
}

func (m *Module) endExemption(w http.ResponseWriter, r *http.Request) {
	ctx, id := r.Context(), r.PathValue("id")
	var service, check string
	err := m.DB.QueryRow(ctx, `SELECT service_id::text,check_key FROM readiness_exemptions WHERE id::text=$1`, id).Scan(&service, &check)
	if v := m.viewer(r); err != nil || !v.Service(service) || !v.Source(check) {
		platform.Error(w, 404, "Exemption not found")
		return
	}
	tag, err := m.DB.Exec(ctx, `UPDATE readiness_exemptions SET ended_at=$2,ended_by=$3 WHERE id::text=$1 AND ended_at IS NULL AND expires_at>$2`, id, m.now(), platform.CurrentUser(r).Username)
	if err != nil {
		platform.Error(w, 500, "Could not end the exemption")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "The exemption is over already")
		return
	}
	audit(m, r, "readiness.exemption.end", service, map[string]any{"exemption": id, "check": check})
	m.changed(r)
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) listRules(w http.ResponseWriter, r *http.Request) {
	list, err := m.rules(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the rules")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) saveRule(w http.ResponseWriter, r *http.Request) {
	var in Rule
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	s, err := m.settings(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not load the settings")
		return
	}
	if err := in.valid(s); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	id, who := r.PathValue("id"), platform.CurrentUser(r).Username
	status, action := 200, "readiness.rule.update"
	var tag pgconn.CommandTag
	if id == "" {
		id, status, action = platform.ID(), 201, "readiness.rule.create"
		tag, err = m.DB.Exec(ctx, `INSERT INTO readiness_rules(id,name,tiers,level_id,alert,block,enabled,updated_by) SELECT $1,$2,$3,$4,$5,$6,$7,$8 WHERE (SELECT count(*) FROM readiness_rules)<50`,
			id, in.Name, in.Tiers, in.LevelID, in.Alert, in.Block, in.Enabled, who)
	} else {
		var there bool
		if m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM readiness_rules WHERE id::text=$1)`, id).Scan(&there) != nil || !there {
			platform.Error(w, 404, "Rule not found")
			return
		}
		tag, err = m.DB.Exec(ctx, `UPDATE readiness_rules SET name=$2,tiers=$3,level_id=$4,alert=$5,block=$6,enabled=$7,updated_by=$8,updated_at=now(),version=version+1 WHERE id::text=$1 AND version=$9`,
			id, in.Name, in.Tiers, in.LevelID, in.Alert, in.Block, in.Enabled, who, in.Version)
	}
	if err != nil {
		if duplicate(err) {
			platform.Error(w, 409, "A rule with this name exists")
			return
		}
		platform.Error(w, 500, "Could not save the rule")
		return
	}
	if tag.RowsAffected() == 0 {
		if status == 201 {
			platform.Error(w, 409, "Keep at most 50 rules")
			return
		}
		conflict(w)
		return
	}
	audit(m, r, action, id, map[string]any{"name": in.Name, "tiers": in.Tiers, "level": in.LevelID, "alert": in.Alert, "block": in.Block, "enabled": in.Enabled})
	m.changed(r)
	m.soon()
	list, err := m.rules(ctx)
	if i := indexRule(list, id); err == nil && i >= 0 {
		platform.JSON(w, status, list[i])
		return
	}
	platform.Error(w, 500, "Could not load the rule")
}

func (m *Module) deleteRule(w http.ResponseWriter, r *http.Request) {
	var name string
	err := m.DB.QueryRow(r.Context(), `DELETE FROM readiness_rules WHERE id::text=$1 RETURNING name`, r.PathValue("id")).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Rule not found")
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not delete the rule")
		return
	}
	audit(m, r, "readiness.rule.delete", r.PathValue("id"), map[string]any{"name": name})
	m.changed(r)
	m.soon()
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
