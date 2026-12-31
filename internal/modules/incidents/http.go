package incidents

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/pluginkit"
)

// Register adds the module's routes.
func (m *Module) Register(private, public *http.ServeMux) {
	private.HandleFunc("GET /api/incidents", m.list)
	private.HandleFunc("POST /api/incidents", m.create)
	private.HandleFunc("GET /api/incidents/settings", m.getSettings)
	private.HandleFunc("PUT /api/incidents/settings", m.putSettings)
	private.HandleFunc("GET /api/incidents/{id}", m.get)
	private.HandleFunc("PATCH /api/incidents/{id}", m.patch)
	private.HandleFunc("POST /api/incidents/{id}/acknowledge", m.transitionHandler("acknowledge"))
	private.HandleFunc("POST /api/incidents/{id}/investigate", m.transitionHandler("investigate"))
	private.HandleFunc("POST /api/incidents/{id}/mitigate", m.transitionHandler("mitigate"))
	private.HandleFunc("POST /api/incidents/{id}/resolve", m.transitionHandler("resolve"))
	private.HandleFunc("POST /api/incidents/{id}/reopen", m.transitionHandler("reopen"))
	private.HandleFunc("POST /api/incidents/{id}/responders", m.addResponder)
	private.HandleFunc("DELETE /api/incidents/{id}/responders/{user}", m.removeResponder)
	private.HandleFunc("POST /api/incidents/{id}/notes", m.addNote)
	private.HandleFunc("PATCH /api/incidents/{id}/notes/{event}", m.editNote)
	private.HandleFunc("DELETE /api/incidents/{id}/notes/{event}", m.deleteNote)
	private.HandleFunc("POST /api/incidents/{id}/events/{event}/pin", m.pin)
	private.HandleFunc("GET /api/incidents/{id}/timeline", m.timeline)
	private.HandleFunc("POST /api/incidents/{id}/merge", m.mergeHandler)
	private.HandleFunc("POST /api/incidents/{id}/signals", m.attachSignal)
	private.HandleFunc("DELETE /api/incidents/{id}/signals/{signal}", m.detachSignal)
	private.HandleFunc("GET /api/incident-rules", m.listRules)
	private.HandleFunc("POST /api/incident-rules", m.saveRule)
	private.HandleFunc("PUT /api/incident-rules/{id}", m.saveRule)
	private.HandleFunc("DELETE /api/incident-rules/{id}", m.deleteRule)
	private.HandleFunc("POST /api/incident-rules/reorder", m.reorderRules)
	private.HandleFunc("POST /api/incident-rules/test", m.testRules)
	m.registerPhases(private, public)
}

// Run processes signals and escalations, and prunes old incidents.
func (m *Module) Run(ctx context.Context) {
	// The platform's own rows; tenants' work runs beside it (tenants.go).
	ctx = own(ctx)
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	prune := time.NewTicker(time.Hour)
	defer prune.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-prune.C:
			m.prune(ctx)
			continue
		case <-m.wake:
		case <-tick.C:
		}
		if err := m.ProcessSignals(ctx); err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "Incidents: processing signals failed", "error", err)
		}
		m.background(ctx)
		m.startTenants(ctx)
	}
}

func (m *Module) prune(ctx context.Context) {
	// Every tenant's, each by its own setting.
	_, _ = m.DB.Exec(tenant.AsPlatform(ctx), `DELETE FROM incidents WHERE state='resolved' AND resolved_at < now() - make_interval(days=>COALESCE((SELECT retention_days FROM incident_settings s WHERE s.tenant_id=incidents.tenant_id),730))`)
}

// IncidentPage is a page of incidents.
type IncidentPage struct {
	Items []*Incident `json:"items"`
	// Next is the number to pass as before for the next page; 0 ends.
	Next int64 `json:"next"`
}

// List answers GET /api/incidents, also for another module.
func (m *Module) List(w http.ResponseWriter, r *http.Request) { m.list(w, r) }

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	state := q.Get("state")
	if state == "" {
		state = "open"
	}
	if state != "open" && state != "resolved" && state != "all" {
		platform.Error(w, 400, "state must be open, resolved or all")
		return
	}
	limit := 50
	if s := q.Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > 200 {
			platform.Error(w, 400, "limit must be 1–200")
			return
		}
		limit = n
	}
	var before int64
	if s := q.Get("before"); s != "" {
		before, _ = strconv.ParseInt(s, 10, 64)
	}
	severity, _ := strconv.Atoi(q.Get("severity"))
	var from, to *time.Time
	for key, dst := range map[string]**time.Time{"from": &from, "to": &to} {
		if s := q.Get(key); s != "" {
			t, err := time.Parse(time.RFC3339, s)
			if err != nil {
				platform.Error(w, 400, key+" must be an RFC 3339 time")
				return
			}
			*dst = &t
		}
	}
	workspace := q.Get("workspace")
	if workspace != "" && !pluginkit.ValidArea(workspace) {
		platform.Error(w, 400, "workspace must be a workspace's ID, such as infrastructure")
		return
	}
	placed := m.placedIn(r.Context())
	u := platform.CurrentUser(r)
	v := m.viewerOf(r)
	out := IncidentPage{Items: []*Incident{}}
	cursor := before
	// Pages are filled after the visibility filter, scanning further when
	// hidden incidents were left out.
	for scans := 0; scans < 10 && len(out.Items) < limit; scans++ {
		rows, err := m.DB.Query(r.Context(), `SELECT `+incidentColumns+` FROM incidents i
 WHERE ($1='all' OR ($1='open' AND i.state<>'resolved') OR ($1='resolved' AND i.state='resolved'))
 AND ($2=0 OR i.number<$2) AND ($3=0 OR i.severity=$3)
 AND ($4='' OR i.title ILIKE '%'||$4||'%' OR i.number::text=ltrim(upper($4),'INC-'))
 AND ($5::timestamptz IS NULL OR COALESCE(i.resolved_at,now())>=$5) AND ($6::timestamptz IS NULL OR i.triggered_at<=$6)
 AND ($7='' OR EXISTS(SELECT 1 FROM incident_responders x WHERE x.incident_id=i.id AND x.user_id::text=$7))
 AND ($8='' OR EXISTS(SELECT 1 FROM incident_resources x WHERE x.incident_id=i.id AND x.asset_id::text=$8))
 AND ($9='' OR EXISTS(SELECT 1 FROM escalation_policies p WHERE p.id=i.escalation_policy_id AND p.team_id::text=$9))
 AND ($18='' OR EXISTS(SELECT 1 FROM incident_resources x WHERE x.incident_id=i.id AND (x.asset_id::text=ANY(string_to_array($18,','))
  OR x.environment_id::text IN (SELECT a.source_ref FROM inventory_assets a WHERE a.id::text=ANY(string_to_array($18,',')) AND a.kind IN ('server','cluster')))))
 AND `+placed+`
 ORDER BY i.number DESC LIMIT $10`, append([]any{state, cursor, severity, q.Get("q"), from, to, mineOf(q.Get("mine"), u.ID), q.Get("asset"), q.Get("team"), limit * 2}, append(placeArgs(workspace), q.Get("on"))...)...)
		if err != nil {
			platform.Error(w, 500, "Could not load incidents")
			return
		}
		batch := []*Incident{}
		for rows.Next() {
			i, err := scanIncident(rows)
			if err != nil {
				rows.Close()
				platform.Error(w, 500, "Could not read incidents")
				return
			}
			batch = append(batch, &i)
		}
		rows.Close()
		if len(batch) == 0 {
			cursor = 0
			break
		}
		if err = m.attach(r.Context(), m.DB, batch); err != nil {
			platform.Error(w, 500, "Could not read incidents")
			return
		}
		for _, i := range m.filter(r, v, batch) {
			if len(out.Items) < limit {
				out.Items = append(out.Items, i)
			}
		}
		cursor = batch[len(batch)-1].Number
		if len(batch) < limit*2 {
			cursor = 0
			break
		}
	}
	if err := m.place(r.Context(), out.Items); err != nil {
		platform.Error(w, 500, "Could not read incidents")
		return
	}
	if len(out.Items) == limit {
		out.Next = out.Items[len(out.Items)-1].Number
	} else if cursor != 0 {
		out.Next = cursor
	}
	platform.JSON(w, 200, out)
}

func mineOf(mine, id string) string {
	if mine == "true" {
		return id
	}
	return ""
}

func (m *Module) get(w http.ResponseWriter, r *http.Request) {
	i, _, ok := m.load(w, r)
	if !ok {
		return
	}
	m.details(r, i)
	platform.JSON(w, 200, i)
}

// ResponderInput adds a person to an incident.
type ResponderInput struct {
	UserID string `json:"userId"`
	Role   string `json:"role"`
	Page   bool   `json:"page"`
}

// IncidentInput opens an incident by hand.
type IncidentInput struct {
	Title              string           `json:"title"`
	Summary            string           `json:"summary"`
	Severity           int              `json:"severity"`
	Resources          []Resource       `json:"resources"`
	AssetIDs           []string         `json:"assetIds"`
	EscalationPolicyID string           `json:"escalationPolicyId"`
	Responders         []ResponderInput `json:"responders"`
	// Workspace is the id of the workspace it is declared in, when that is
	// not Incidents: it lists there too.
	Workspace string `json:"workspace"`
}

func (m *Module) create(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin", "operator") {
		return
	}
	var in IncidentInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Title = strings.TrimSpace(in.Title)
	if in.Title == "" || len(in.Title) > 200 || in.Severity < 1 || in.Severity > 4 {
		platform.Error(w, 400, "An incident needs a title of up to 200 characters and a severity of 1–4")
		return
	}
	if in.Workspace != "" && !pluginkit.ValidArea(in.Workspace) {
		platform.Error(w, 400, "workspace must be a workspace's ID, such as infrastructure")
		return
	}
	if inTenant(r.Context()) && len(in.Resources)+len(in.AssetIDs) > 0 {
		platform.Error(w, 400, "An incident in a tenant is described in words, without resources")
		return
	}
	reach := platform.Reaching(r, "read")
	for _, res := range in.Resources {
		if res.Kind == "" || res.ID == "" || (res.Kind != "asset" && !reach(res.Kind, res.ID)) {
			platform.Error(w, 403, "You may not name a resource you cannot read")
			return
		}
	}
	for _, a := range in.AssetIDs {
		in.Resources = append(in.Resources, Resource{Kind: "asset", ID: a, AssetID: a})
	}
	if in.EscalationPolicyID != "" && !m.policyKnown(r.Context(), m.DB, in.EscalationPolicyID) {
		platform.Error(w, 400, "Unknown escalation policy")
		return
	}
	u := platform.CurrentUser(r)
	ctx, p := withPending(r.Context())
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		platform.Error(w, 500, "Could not open the incident")
		return
	}
	defer tx.Rollback(ctx)
	req := Request{Title: in.Title, Summary: in.Summary, Severity: in.Severity, Source: "manual", Resources: in.Resources, EscalationPolicyID: in.EscalationPolicyID, Actor: actorOf(u)}
	id, err := m.insert(ctx, tx, req, Rule{}, "", "")
	if err == nil {
		_, err = tx.Exec(ctx, `UPDATE incidents SET signal_count=0,made_in=$2 WHERE id=$1`, id, in.Workspace)
	}
	for _, rp := range in.Responders {
		if err == nil {
			err = m.responder(ctx, tx, id, rp, actorOf(u))
		}
	}
	if err == nil {
		err = platform.AuditTx(ctx, tx, r, "incident.create", id, "success", nil, in)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		p.reset()
		m.writeErr(w, err)
		return
	}
	m.fire(context.WithoutCancel(ctx), p)
	i, _ := m.byRef(r.Context(), m.DB, id)
	m.filter(r, m.viewerOf(r), []*Incident{&i})
	platform.JSON(w, 201, i)
}

// IncidentPatch changes an incident's fields.
type IncidentPatch struct {
	Title              *string  `json:"title"`
	Summary            *string  `json:"summary"`
	Severity           *int     `json:"severity"`
	Urgency            *string  `json:"urgency"`
	AssetIDs           []string `json:"assetIds"`
	EscalationPolicyID *string  `json:"escalationPolicyId"`
	Version            int      `json:"version"`
}

func (m *Module) patch(w http.ResponseWriter, r *http.Request) {
	i, _, ok := m.loadFor(w, r, "edit")
	if !ok {
		return
	}
	var in IncidentPatch
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Version != i.Version {
		platform.Error(w, 409, errChanged.Error())
		return
	}
	after := *i
	if in.Title != nil {
		t := strings.TrimSpace(*in.Title)
		if t == "" || len(t) > 200 {
			platform.Error(w, 400, "A title is 1–200 characters")
			return
		}
		after.Title = t
	}
	if in.Summary != nil {
		if len(*in.Summary) > 20000 {
			platform.Error(w, 400, "A summary is at most 20,000 characters")
			return
		}
		after.Summary = *in.Summary
	}
	if in.Severity != nil {
		if *in.Severity < 1 || *in.Severity > 4 {
			platform.Error(w, 400, "severity must be 1–4")
			return
		}
		after.Severity = *in.Severity
		after.Urgency = urgencyOf(after.Severity)
	}
	if in.Urgency != nil {
		if *in.Urgency != "high" && *in.Urgency != "low" {
			platform.Error(w, 400, "urgency must be high or low")
			return
		}
		after.Urgency = *in.Urgency
	}
	if in.EscalationPolicyID != nil {
		after.EscalationPolicyID = *in.EscalationPolicyID
	}
	if inTenant(r.Context()) && len(in.AssetIDs) > 0 {
		platform.Error(w, 400, "An incident in a tenant is described in words, without resources")
		return
	}
	if after.EscalationPolicyID != i.EscalationPolicyID && after.EscalationPolicyID != "" && !m.policyKnown(r.Context(), m.DB, after.EscalationPolicyID) {
		platform.Error(w, 400, "Unknown escalation policy")
		return
	}
	u := platform.CurrentUser(r)
	ctx, p := withPending(r.Context())
	err := m.tx(ctx, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE incidents SET title=$2,summary=$3,severity=$4,urgency=$5,escalation_policy_id=$6,
 next_escalation_at=CASE WHEN $6::uuid IS DISTINCT FROM escalation_policy_id AND $6::uuid IS NOT NULL AND state='triggered' AND suppressed='' THEN now() ELSE next_escalation_at END,
 version=version+1,updated_at=now() WHERE id=$1 AND version=$7`, i.ID, after.Title, after.Summary, after.Severity, after.Urgency, nullID(after.EscalationPolicyID), in.Version)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return errChanged
		}
		if after.Severity != i.Severity {
			if _, err = addEvent(ctx, tx, i.ID, "severity", actorOf(u), "", map[string]any{"from": i.Severity, "to": after.Severity}); err != nil {
				return err
			}
		}
		for _, a := range in.AssetIDs {
			if err = addResources(ctx, tx, i.ID, []Resource{{Kind: "asset", ID: a, AssetID: a}}); err != nil {
				return err
			}
		}
		if after.Title != i.Title || after.Summary != i.Summary || after.EscalationPolicyID != i.EscalationPolicyID {
			if _, err = addEvent(ctx, tx, i.ID, "edit", actorOf(u), "", map[string]any{"title": after.Title != i.Title, "summary": after.Summary != i.Summary, "policy": after.EscalationPolicyID != i.EscalationPolicyID}); err != nil {
				return err
			}
		}
		m.afterCommit(ctx, "incident.updated", i.ID)
		return platform.AuditTx(ctx, tx, r, "incident.update", i.ID, "success", map[string]any{"title": i.Title, "severity": i.Severity}, map[string]any{"title": after.Title, "severity": after.Severity})
	})
	m.respond(w, r, p, i.ID, err)
}

// IncidentTransition is the optional message of a state change.
type IncidentTransition struct {
	Message string `json:"message"`
}

func (m *Module) transitionHandler(action string) http.HandlerFunc {
	to := map[string]string{"acknowledge": "acknowledged", "investigate": "investigating", "mitigate": "mitigated", "resolve": "resolved", "reopen": "triggered"}[action]
	return func(w http.ResponseWriter, r *http.Request) {
		i, _, ok := m.loadFor(w, r, map[bool]string{true: "resolve", false: "acknowledge"}[action == "resolve" || action == "reopen"])
		if !ok {
			return
		}
		var in IncidentTransition
		if r.ContentLength != 0 && !platform.Decode(w, r, &in) {
			return
		}
		if len(in.Message) > 2000 {
			platform.Error(w, 400, "A message is at most 2,000 characters")
			return
		}
		if action == "reopen" && (i.ResolvedAt == nil || m.now().Sub(*i.ResolvedAt) > 7*24*time.Hour) {
			platform.Error(w, 409, "Only incidents resolved within 7 days can be reopened")
			return
		}
		a := actorOf(platform.CurrentUser(r))
		ctx, p := withPending(r.Context())
		err := m.tx(ctx, func(tx pgx.Tx) error {
			var err error
			if action == "reopen" {
				err = m.reopen(ctx, tx, i.ID, a, in.Message)
			} else {
				err = m.transition(ctx, tx, i.ID, to, a, in.Message, "manual")
			}
			if err != nil {
				return err
			}
			return platform.AuditTx(ctx, tx, r, "incident."+action, i.ID, "success", map[string]any{"state": i.State}, map[string]any{"state": to, "access": accessWhy(i, platform.CurrentUser(r))})
		})
		m.respond(w, r, p, i.ID, err)
	}
}

// accessWhy says how someone may act on an incident, for the audit trail:
// a responder acting beyond their role is recorded as such.
func accessWhy(i *Incident, u platform.User) string {
	if u.Role == "admin" || u.Role == "operator" {
		return u.Role
	}
	for _, p := range i.Responders {
		if p.UserID == u.ID {
			return "incident responder"
		}
	}
	return "team or Incident management"
}

// tx runs f in a transaction.
func (m *Module) tx(ctx context.Context, f func(tx pgx.Tx) error) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err = f(tx); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// respond answers with the incident after a change, or the error.
func (m *Module) respond(w http.ResponseWriter, r *http.Request, p *pending, id string, err error) {
	if err != nil {
		p.reset()
		m.writeErr(w, err)
		return
	}
	m.fire(context.WithoutCancel(r.Context()), p)
	i, err := m.byRef(r.Context(), m.DB, id)
	if err != nil {
		platform.JSON(w, 200, map[string]bool{"ok": true})
		return
	}
	list := m.filter(r, m.viewerOf(r), []*Incident{&i})
	if len(list) == 0 {
		platform.JSON(w, 200, map[string]bool{"ok": true})
		return
	}
	m.details(r, list[0])
	platform.JSON(w, 200, list[0])
}

type httpError struct {
	status  int
	message string
}

func (e httpError) Error() string { return e.message }

// Status is the HTTP status, for other modules that call this one.
func (e httpError) Status() int { return e.status }

func (m *Module) writeErr(w http.ResponseWriter, err error) {
	var he httpError
	switch {
	case errors.As(err, &he):
		platform.Error(w, he.status, he.message)
	case errors.Is(err, errNotFound):
		platform.Error(w, 404, "Incident not found")
	case errors.Is(err, errChanged), errors.Is(err, errState):
		platform.Error(w, 409, err.Error())
	default:
		slog.Error("Incidents: request failed", "error", err)
		platform.Error(w, 500, "Could not change the incident")
	}
}
