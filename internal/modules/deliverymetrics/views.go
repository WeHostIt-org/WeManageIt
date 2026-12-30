package deliverymetrics

import (
	"context"
	"encoding/csv"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Service is something that is deployed: a stack, a GitOps sync, or a
// project of a webhook source.
type Service struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Team string `json:"team"`
	// Environment replaces the one its deployments name, when set.
	Environment string `json:"environment"`
	// MergedInto counts its deployments as another service's.
	MergedInto string `json:"mergedInto"`
	// Origin is stack, gitops, server or the webhook source's name.
	Origin      string     `json:"origin"`
	StackID     string     `json:"stackId"`
	Deployments int        `json:"deployments"`
	LastAt      *time.Time `json:"lastAt"`
	Revision    int        `json:"revision"`

	server, source string
}

// ServiceInput changes a service. An empty name goes back to its own.
type ServiceInput struct {
	Name        string `json:"name"`
	Team        string `json:"team"`
	Environment string `json:"environment"`
	MergedInto  string `json:"mergedInto"`
	Revision    int    `json:"revision"`
}

func (m *Module) services(ctx context.Context) (map[string]Service, error) {
	rows, err := m.DB.Query(ctx, `SELECT s.id::text,s.ref,s.name,s.team,s.environment,COALESCE(s.merged_into::text,''),COALESCE(s.stack_id::text,''),COALESCE(s.server_id::text,''),s.revision,
 count(d.id),max(d.at),COALESCE(max(x.name),max(d.source_name),'') FROM delivery_metric_services s LEFT JOIN delivery_metric_deployments d ON d.service_id=s.id LEFT JOIN delivery_metric_sources x ON x.id=d.source_id GROUP BY s.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Service{}
	for rows.Next() {
		var s Service
		var ref string
		if err := rows.Scan(&s.ID, &ref, &s.Name, &s.Team, &s.Environment, &s.MergedInto, &s.StackID, &s.server, &s.Revision, &s.Deployments, &s.LastAt, &s.source); err != nil {
			return nil, err
		}
		s.Origin, _, _ = strings.Cut(ref, ":")
		switch s.Origin {
		case "on":
			s.Origin = "server"
		case "source":
			s.Origin = s.source
		}
		out[s.ID] = s
	}
	return out, rows.Err()
}

// final follows merges to the service that is counted.
func final(all map[string]Service, id string) Service {
	s := all[id]
	for n := 0; n < 10 && s.MergedInto != ""; n++ {
		next, ok := all[s.MergedInto]
		if !ok {
			break
		}
		s = next
	}
	return s
}

// sees says whether the person making r may see a service: one of a stack
// or a server with that, any other with everything or the right to manage.
func (m *Module) sees(r *http.Request) func(Service) bool {
	reach := platform.Reaching(r, "read")
	if platform.Everything(reach) || m.manages(r) {
		return func(Service) bool { return true }
	}
	return func(s Service) bool {
		return (s.StackID != "" && reach("stack", s.StackID)) || (s.StackID == "" && s.server != "" && reach("server", s.server))
	}
}

// lookback is how long before a time a commit is remembered, to tell going
// back to it from a new change.
const lookback = 90 * 24 * time.Hour

// data is every deployment and incident that may bear on a time, already
// classified.
type data struct {
	deploys   []Deployment
	incidents []Incident
	services  map[string]Service
}

func (m *Module) load(ctx context.Context, d Definitions, from time.Time) (data, error) {
	var out data
	var err error
	if out.services, err = m.services(ctx); err != nil {
		return out, err
	}
	rows, err := m.DB.Query(ctx, `SELECT d.id::text,d.service_id::text,COALESCE(x.name,NULLIF(d.source_name,''),'core'),d.environment,d.kind,d.label,d.at,d.state,d.commit,d.committed_at,d.url,COALESCE(d.job_id::text,''),d.rollback,d.hotfix
 FROM delivery_metric_deployments d LEFT JOIN delivery_metric_sources x ON x.id=d.source_id WHERE d.at>=$1`, from.Add(-lookback))
	if err != nil {
		return out, err
	}
	if out.deploys, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (Deployment, error) {
		var x Deployment
		var service string
		err := row.Scan(&x.ID, &service, &x.Source, &x.Environment, &x.Kind, &x.Label, &x.At, &x.State, &x.Commit, &x.CommittedAt, &x.URL, &x.JobID, &x.Rollback, &x.Hotfix)
		own, s := out.services[service], final(out.services, service)
		x.ServiceID, x.Service, x.Team, x.refs = s.ID, s.Name, s.Team, refs{s.StackID, s.server}
		x.Environment = environmentFor(d, s, own, x.Environment)
		return x, err
	}); err != nil {
		return out, err
	}
	// Kinds that do not count are no deployments at all: they are not
	// blamed, and bring no commit.
	out.deploys = slices.DeleteFunc(out.deploys, func(x Deployment) bool { return x.Kind != External && !slices.Contains(d.Kinds, x.Kind) })
	if out.incidents, err = m.incidents(ctx, d, from, out.services); err != nil {
		return out, err
	}
	var unhealthy []outage
	if d.UnhealthyMinute > 0 {
		rows, err = m.DB.Query(ctx, `SELECT resource_id,started_at FROM alerts WHERE resource_kind='stack' AND type='stack_state' AND level<>'info' AND started_at>=$1`, from.Add(-lookback))
		if err != nil {
			return out, err
		}
		if unhealthy, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (outage, error) {
			var o outage
			err := row.Scan(&o.stack, &o.at)
			return o, err
		}); err != nil {
			return out, err
		}
	}
	classify(d, out.deploys, out.incidents, unhealthy)
	return out, nil
}

// environmentFor is a deployment's environment: the one set on its service,
// else its own, else what the definitions say of untagged ones.
func environmentFor(d Definitions, s, own Service, named string) string {
	for _, e := range []string{own.Environment, s.Environment, named, d.Untagged} {
		if e != "" {
			return e
		}
	}
	return "unknown"
}

func (m *Module) incidents(ctx context.Context, d Definitions, from time.Time, services map[string]Service) ([]Incident, error) {
	restored := "i.resolved_at"
	if d.Restored == "mitigated" {
		restored = "LEAST(i.mitigated_at,i.resolved_at)"
	}
	rows, err := m.DB.Query(ctx, `SELECT i.id::text,i.number,i.title,i.severity,i.triggered_at,`+restored+`,
 COALESCE(array_agg(DISTINCT r.resource_id) FILTER (WHERE r.kind='stack'),'{}'),COALESCE(array_agg(DISTINCT COALESCE(r.environment_id::text,r.resource_id)) FILTER (WHERE r.environment_id IS NOT NULL OR r.kind IN ('environment','server')),'{}')
 FROM incidents i LEFT JOIN incident_resources r ON r.incident_id=i.id
 WHERE i.merged_into IS NULL AND i.resolve_reason<>'merged' AND i.suppressed='' AND i.tenant_id=1 AND (i.resolved_at IS NULL OR i.resolved_at>=$1) GROUP BY i.id`, from.Add(-lookback))
	if err != nil {
		return nil, err
	}
	byStack := map[string]Service{}
	for _, s := range services {
		if s.StackID != "" {
			byStack[s.StackID] = final(services, s.ID)
		}
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Incident, error) {
		var x Incident
		err := row.Scan(&x.ID, &x.Number, &x.Title, &x.Severity, &x.OpenedAt, &x.RestoredAt, &x.stacks, &x.servers)
		if x.RestoredAt != nil {
			s := max(x.RestoredAt.Sub(x.OpenedAt).Seconds(), 0)
			x.RestoreSeconds = &s
		}
		slices.Sort(x.stacks)
		for _, id := range x.stacks {
			if s, ok := byStack[id]; ok {
				x.ServiceID, x.Service, x.Team, x.Environment = s.ID, s.Name, s.Team, environmentFor(d, s, s, "")
				break
			}
		}
		return x, err
	})
}

// limited keeps what the person making r may see. Incidents they may not
// open are counted without saying what they are.
func (m *Module) limited(r *http.Request, all data) data {
	sees := m.sees(r)
	seen := func(id string) bool { s, ok := all.services[id]; return ok && sees(s) }
	out := data{services: all.services}
	for _, x := range all.deploys {
		if seen(x.ServiceID) {
			out.deploys = append(out.deploys, x)
		}
	}
	everything := platform.Everything(platform.Reaching(r, "read"))
	for _, x := range all.incidents {
		if (x.ServiceID == "" && everything) || (x.ServiceID != "" && seen(x.ServiceID)) {
			out.incidents = append(out.incidents, x)
		}
	}
	return out
}

func (m *Module) filter(r *http.Request) (Filter, string) {
	q := r.URL.Query()
	f := Filter{To: m.now().UTC(), Service: q.Get("service"), Team: q.Get("team"), Environment: q.Get("environment")}
	days := 30
	if s := q.Get("days"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > 730 {
			return f, "days is 1 to 730"
		}
		days = n
	}
	f.From = f.To.AddDate(0, 0, -days)
	for _, x := range []struct {
		s  string
		at *time.Time
	}{{q.Get("from"), &f.From}, {q.Get("to"), &f.To}} {
		if x.s != "" {
			t, err := time.Parse(time.RFC3339, x.s)
			if err != nil {
				return f, "Give from and to as RFC 3339 times"
			}
			*x.at = t
		}
	}
	if span := f.To.Sub(f.From); span < time.Hour || span > 731*24*time.Hour {
		return f, "Choose a time of 1 hour to 731 days"
	}
	return f, ""
}

func (f Filter) before() Filter {
	p := f
	p.From, p.To = f.From.Add(-f.To.Sub(f.From)), f.From
	return p
}

// read loads what a request asks for, answering it when it cannot.
func (m *Module) read(w http.ResponseWriter, r *http.Request) (data, Definitions, Filter, bool) {
	f, msg := m.filter(r)
	if msg != "" {
		platform.Error(w, 400, msg)
		return data{}, Definitions{}, f, false
	}
	s, err := m.settings(r.Context(), m.DB)
	if err == nil {
		var all data
		if all, err = m.load(r.Context(), s.Definitions, f.before().From); err == nil {
			return m.limited(r, all), s.Definitions, f, true
		}
	}
	platform.Error(w, 500, "Could not load the delivery metrics")
	return data{}, Definitions{}, f, false
}

// ServiceSummary is one service's numbers.
type ServiceSummary struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Team        string  `json:"team"`
	Environment string  `json:"environment"`
	Summary     Summary `json:"summary"`
}

// Overview is the four metrics over a time and the same length before it.
type Overview struct {
	From     time.Time `json:"from"`
	To       time.Time `json:"to"`
	Timezone string    `json:"timezone"`
	Summary  Summary   `json:"summary"`
	// Unit is what a point of the trend covers: day, week or month.
	Unit     string           `json:"unit"`
	Trend    []Point          `json:"trend"`
	Lead     Distribution     `json:"lead"`
	Restore  Distribution     `json:"restore"`
	Services []ServiceSummary `json:"services"`
	// Teams and Environments are what one can filter by.
	Teams        []string `json:"teams"`
	Environments []string `json:"environments"`
	// Manage says the caller may change definitions, services and sources.
	Manage bool `json:"manage"`
}

func overviewOf(d Definitions, x data, f Filter) Overview {
	out := Overview{From: f.From, To: f.To, Timezone: d.Timezone, Summary: summarize(d, x.deploys, x.incidents, f), Services: []ServiceSummary{}, Teams: []string{}, Environments: []string{}}
	p := summarize(d, x.deploys, x.incidents, f.before())
	out.Summary.Frequency.Previous, out.Summary.Lead.Previous, out.Summary.Failure.Previous, out.Summary.Restore.Previous = p.Frequency.Value, p.Lead.Value, p.Failure.Value, p.Restore.Value
	out.Unit, out.Trend = trend(d, x.deploys, x.incidents, f)
	out.Lead = distribution(leads(deployed(d, x.deploys, f, LeadTime)))
	out.Restore = distribution(restores(restored(d, x.incidents, f, false)))
	seen := map[string]bool{}
	add := func(id, name, team, environment string) {
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		g := f
		g.Service = id
		out.Services = append(out.Services, ServiceSummary{id, name, team, environment, summarize(d, x.deploys, x.incidents, g)})
	}
	for _, y := range deployed(d, x.deploys, f, "") {
		add(y.ServiceID, y.Service, y.Team, y.Environment)
	}
	for _, y := range restored(d, x.incidents, f, false) {
		add(y.ServiceID, y.Service, y.Team, y.Environment)
	}
	sort.SliceStable(out.Services, func(a, b int) bool {
		p, q := out.Services[a], out.Services[b]
		if p.Summary.Deployments != q.Summary.Deployments {
			return p.Summary.Deployments > q.Summary.Deployments
		}
		return strings.ToLower(p.Name)+p.ID < strings.ToLower(q.Name)+q.ID
	})
	for _, y := range x.deploys {
		if y.Team != "" && !slices.Contains(out.Teams, y.Team) {
			out.Teams = append(out.Teams, y.Team)
		}
		if !slices.Contains(out.Environments, y.Environment) {
			out.Environments = append(out.Environments, y.Environment)
		}
	}
	slices.Sort(out.Teams)
	slices.Sort(out.Environments)
	return out
}

func (m *Module) overview(w http.ResponseWriter, r *http.Request) {
	x, d, f, ok := m.read(w, r)
	if !ok {
		return
	}
	out := overviewOf(d, x, f)
	out.Manage = m.manages(r)
	platform.JSON(w, 200, out)
}

// maxList is how many of the newest a list shows; Total counts them all.
const maxList = 500

// DeploymentList is the deployments behind a number, newest first.
type DeploymentList struct {
	Total int          `json:"total"`
	Items []Deployment `json:"items"`
}

// IncidentList is the incidents behind time to restore, newest first.
type IncidentList struct {
	Total int        `json:"total"`
	Items []Incident `json:"items"`
}

func (m *Module) listDeployments(w http.ResponseWriter, r *http.Request) {
	metric := r.URL.Query().Get("metric")
	if !slices.Contains([]string{"", Frequency, LeadTime, "failed"}, metric) {
		platform.Error(w, 400, "metric is frequency, lead or failed")
		return
	}
	x, d, f, ok := m.read(w, r)
	if !ok {
		return
	}
	list := deployed(d, x.deploys, f, metric)
	slices.Reverse(list)
	platform.JSON(w, 200, DeploymentList{len(list), list[:min(len(list), maxList)]})
}

func (m *Module) listIncidents(w http.ResponseWriter, r *http.Request) {
	x, d, f, ok := m.read(w, r)
	if !ok {
		return
	}
	list := restored(d, x.incidents, f, r.URL.Query().Get("open") == "true")
	sort.SliceStable(list, func(a, b int) bool { return list[a].OpenedAt.After(list[b].OpenedAt) })
	out := IncidentList{len(list), list[:min(len(list), maxList)]}
	if m.IncidentsVisible != nil {
		ids := []string{}
		for _, i := range out.Items {
			ids = append(ids, i.ID)
		}
		may := m.IncidentsVisible(r, ids)
		for i := range out.Items {
			if !may[out.Items[i].ID] {
				out.Items[i].ID, out.Items[i].Number, out.Items[i].Title = "", 0, ""
			}
		}
	}
	platform.JSON(w, 200, out)
}

// cell keeps a spreadsheet from running a value as a formula.
func cell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r\n", rune(s[0])) {
		return "'" + s
	}
	return s
}

func (m *Module) export(w http.ResponseWriter, r *http.Request) {
	x, d, f, ok := m.read(w, r)
	if !ok {
		return
	}
	list := deployed(d, x.deploys, f, "")
	platform.Audit(m.DB, r, "deliverymetrics.export", strconv.Itoa(len(list))+" deployments", "success")
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="deployments-`+f.From.Format("20060102")+`-`+f.To.Format("20060102")+`.csv"`)
	c := csv.NewWriter(w)
	_ = c.Write([]string{"finished", "service", "team", "environment", "source", "kind", "label", "state", "commit", "committed", "lead_seconds", "rollback", "hotfix", "failures", "url"})
	for _, y := range list {
		committed, lead := "", ""
		if y.CommittedAt != nil {
			committed = y.CommittedAt.UTC().Format(time.RFC3339)
		}
		if y.LeadSeconds != nil {
			lead = strconv.FormatFloat(*y.LeadSeconds, 'f', 0, 64)
		}
		_ = c.Write([]string{y.At.UTC().Format(time.RFC3339), cell(y.Service), cell(y.Team), cell(y.Environment), cell(y.Source), y.Kind, cell(y.Label), y.State, y.Commit, committed, lead,
			strconv.FormatBool(y.Rollback), strconv.FormatBool(y.Hotfix), cell(strings.Join(y.Failures, " ")), cell(y.URL)})
	}
	c.Flush()
}

func (m *Module) listServices(w http.ResponseWriter, r *http.Request) {
	all, err := m.services(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the services")
		return
	}
	sees := m.sees(r)
	out := []Service{}
	for _, s := range all {
		if sees(s) {
			if t, ok := all[s.MergedInto]; ok && !sees(t) {
				s.MergedInto = ""
			}
			out = append(out, s)
		}
	}
	sort.Slice(out, func(a, b int) bool {
		return strings.ToLower(out[a].Name)+out[a].ID < strings.ToLower(out[b].Name)+out[b].ID
	})
	platform.JSON(w, 200, out)
}

func (m *Module) updateService(w http.ResponseWriter, r *http.Request) {
	var in ServiceInput
	if !platform.RequireRole(w, r, "admin") || !platform.Decode(w, r, &in) {
		return
	}
	in.Name, in.Team, in.Environment = strings.TrimSpace(in.Name), strings.TrimSpace(in.Team), strings.TrimSpace(in.Environment)
	if len([]rune(in.Name)) > 120 || len([]rune(in.Team)) > 60 || len([]rune(in.Environment)) > 60 {
		platform.Error(w, 400, "Names have up to 120 characters, teams and environments up to 60")
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	fail := func() { platform.Error(w, 500, "Could not save the service") }
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		fail()
		return
	}
	defer tx.Rollback(ctx)
	// Merges are checked one at a time, so two cannot close a circle.
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.deliverymetrics.merge'))`); err != nil {
		fail()
		return
	}
	var before ServiceInput
	err = tx.QueryRow(ctx, `SELECT name,team,environment,COALESCE(merged_into::text,''),revision FROM delivery_metric_services WHERE id::text=$1`, id).Scan(&before.Name, &before.Team, &before.Environment, &before.MergedInto, &before.Revision)
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Service not found")
		return
	}
	if err != nil {
		fail()
		return
	}
	var into any
	if in.MergedInto != "" {
		// Into a service that is counted itself, and not one that others
		// were merged into already: one step, so nothing goes in circles.
		var ok bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM delivery_metric_services WHERE id::text=$1 AND id::text<>$2 AND merged_into IS NULL) AND NOT EXISTS(SELECT 1 FROM delivery_metric_services WHERE merged_into::text=$2)`, in.MergedInto, id).Scan(&ok); err != nil {
			fail()
			return
		}
		if !ok {
			platform.Error(w, 400, "Merge into another service that is not merged itself; a service others are merged into cannot be merged")
			return
		}
		into = in.MergedInto
	}
	tag, err := tx.Exec(ctx, `UPDATE delivery_metric_services SET named=($3<>'' AND (named OR $3<>name)),name=COALESCE(NULLIF($3,''),name),team=$4,environment=$5,merged_into=$6,revision=revision+1 WHERE id::text=$1 AND revision=$2`,
		id, in.Revision, in.Name, in.Team, in.Environment, into)
	if err == nil && tag.RowsAffected() == 0 {
		platform.Error(w, 409, "This service changed since you opened it; reload it")
		return
	}
	in.Revision++
	if err != nil || platform.AuditTx(ctx, tx, r, "deliverymetrics.service.update", id, "success", before, in) != nil || tx.Commit(ctx) != nil {
		fail()
		return
	}
	platform.JSON(w, 200, in)
}

// systemRequest reads everything, for the report.
func systemRequest(ctx context.Context) *http.Request {
	return (&http.Request{Method: "GET", URL: &url.URL{}, Header: http.Header{}}).WithContext(platform.WithUser(ctx, platform.User{ID: "system", Role: "admin"}))
}
