package monitoring

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"
	alertsmod "wemanageit/internal/modules/alerts"

	"wemanageit/internal/platform"
	"wemanageit/internal/sections"
)

// shownItems leaves out the items about sections the person hid (or an
// administrator hid for them), by the page each item opens, except
// critical ones, as notifications do; the image update and failed
// deployment counts follow. Counts from items are made after this.
func shownItems(e sections.Effective, out *Infrastructure) {
	if !e.Hides() {
		return
	}
	items := []Item{}
	failed := 0
	for _, it := range out.Items {
		if !e.Shows(sections.ForPage(it.Page), it.Level) {
			continue
		}
		if it.Source == "deployment" {
			failed++
		}
		items = append(items, it)
	}
	out.Items, out.Counts.FailedDeployments = items, failed
	if !e.Visible(sections.ForPage("Image updates")) {
		out.Counts.ImageUpdates = 0
	}
}

// Infrastructure is the Infrastructure overview: every server the caller
// may read with its live usage and agent, what needs attention across
// servers, containers, stacks, clusters and deployments, and counts.
type Infrastructure struct {
	GeneratedAt time.Time `json:"generatedAt"`
	// LiveSeconds is how often usage refreshes while the page is open;
	// IntervalSeconds how often it does otherwise (and history is kept).
	LiveSeconds     int           `json:"liveSeconds"`
	IntervalSeconds int           `json:"intervalSeconds"`
	Counts          Counts        `json:"counts"`
	Servers         []ServerState `json:"servers"`
	Items           []Item        `json:"items"`
	// Unavailable names the sources that could not be read; the rest is
	// still shown.
	Unavailable []string `json:"unavailable"`
}

type Counts struct {
	Servers           int `json:"servers"`
	Online            int `json:"online"`
	Offline           int `json:"offline"`
	Critical          int `json:"critical"`
	Warnings          int `json:"warnings"`
	Firing            int `json:"firing"`
	ImageUpdates      int `json:"imageUpdates"`
	FailedDeployments int `json:"failedDeployments"`
}

// Item is one thing that needs attention. Source is alert (an open alert),
// threshold (a usage threshold breach), agent (an offline agent),
// image-updates or deployment. Page is where it is handled.
type Item struct {
	ID            string `json:"id"`
	Source        string `json:"source"`
	Category      string `json:"category"`
	Level         string `json:"level"`
	Title         string `json:"title"`
	Detail        string `json:"detail"`
	EnvironmentID string `json:"environmentId"`
	Environment   string `json:"environment"`
	ResourceKind  string `json:"resourceKind"`
	ResourceID    string `json:"resourceId"`
	ResourceName  string `json:"resourceName"`
	Page          string `json:"page"`
	// JobID is the execution of a failed deployment.
	JobID    string       `json:"jobId,omitempty"`
	Incident *IncidentRef `json:"incident"`
	At       time.Time    `json:"at"`
}

// IncidentRef is the open incident an alert belongs to.
type IncidentRef struct {
	Number int64  `json:"number"`
	Title  string `json:"title"`
	State  string `json:"state"`
}

// infrastructureAlerts are the alert types the overview lists. Usage
// alerts come from this module's own threshold alerts instead.
var infrastructureAlerts = []string{"server_unreachable", "container_state", "stack_state", "swarm_health", "proxmox_health", "proxmox_guest_stopped", "proxmox_disk_health", "proxmox_capacity"}

// watch records that someone has the overview open, so the active Core
// samples live (see Run). Each Core writes it at most every five seconds.
func (m *Module) watch(ctx context.Context) {
	now := time.Now().Unix()
	last := m.lastWatch.Load()
	if now-last < 5 || !m.lastWatch.CompareAndSwap(last, now) {
		return
	}
	_, _ = m.DB.Exec(ctx, `UPDATE monitoring_settings SET live_until=now()+make_interval(secs=>$1)`, LiveSeconds*3)
}

func (m *Module) infrastructure(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	m.watch(ctx)
	reach := platform.Reaching(r, "read")
	out := Infrastructure{GeneratedAt: time.Now().UTC(), LiveSeconds: LiveSeconds, Items: []Item{}, Unavailable: []string{}}
	if s, err := m.settings(ctx); err == nil {
		out.IntervalSeconds = s.IntervalSeconds
	}
	servers, err := m.servers(ctx, reach)
	if err != nil {
		platform.Error(w, 500, "Could not load servers")
		return
	}
	out.Servers = servers
	add := func(source string, err error) bool {
		if err != nil {
			out.Unavailable = append(out.Unavailable, source)
			return false
		}
		return true
	}
	visible := map[string]ServerState{}
	for _, s := range servers {
		visible[s.EnvironmentID] = s
	}

	alerts, usage, err := m.openAlerts(ctx, reach, platform.CurrentUser(r).Role == "admin", visible)
	if add("alerts", err) {
		out.Items = append(out.Items, alerts...)
	}
	unreachable := map[string]bool{}
	for _, a := range alerts {
		if a.ResourceKind == "environment" {
			unreachable[a.EnvironmentID] = true
		}
	}
	for _, s := range servers {
		out.Counts.Servers++
		switch {
		case s.Agent == nil:
		case s.Agent.Online:
			out.Counts.Online++
		case s.Agent.Approved && !s.Agent.Revoked:
			out.Counts.Offline++
			if !unreachable[s.EnvironmentID] {
				out.Items = append(out.Items, Item{ID: "agent:" + s.EnvironmentID, Source: "agent", Category: "Server", Level: "critical",
					Title: s.Name + " agent is offline", Detail: "No report from its agent since it was last seen",
					EnvironmentID: s.EnvironmentID, Environment: s.Name, ResourceKind: "environment", ResourceID: s.EnvironmentID, ResourceName: s.Name,
					Page: "Servers", At: s.Agent.LastSeen})
			}
		}
		for _, a := range s.Alerts {
			label := map[string]string{"cpu": "CPU", "memory": "Memory", "disk": "Disk"}[a.Resource]
			out.Items = append(out.Items, Item{ID: fmt.Sprintf("threshold:%d", a.ID), Source: "threshold", Category: "Server", Level: a.Level,
				Title:  fmt.Sprintf("%s usage on %s is %.0f%%", label, s.Name, a.Value),
				Detail: fmt.Sprintf("Above the %s threshold of %.0f%%", a.Level, a.Threshold), EnvironmentID: s.EnvironmentID, Environment: s.Name,
				ResourceKind: "environment", ResourceID: s.EnvironmentID, ResourceName: s.Name, Page: "Monitoring", Incident: usage["usage:"+s.EnvironmentID+":"+a.Resource], At: a.StartedAt})
		}
	}

	updates, err := m.imageUpdates(ctx, visible)
	if add("image updates", err) {
		for _, u := range updates {
			out.Counts.ImageUpdates += int(u.count)
		}
		out.Items = append(out.Items, updates.items()...)
	}
	failed, err := m.failedDeployments(ctx, reach, visible)
	if add("deployments", err) {
		out.Counts.FailedDeployments = len(failed)
		out.Items = append(out.Items, failed...)
	}
	if e, err := sections.ForUser(ctx, m.DB, platform.CurrentUser(r).ID); err == nil {
		shownItems(e, &out)
	}

	for _, it := range out.Items {
		switch it.Level {
		case "critical":
			out.Counts.Critical++
		case "warning":
			out.Counts.Warnings++
		}
		if it.Source == "alert" || it.Source == "threshold" {
			out.Counts.Firing++
		}
	}
	rank := map[string]int{"critical": 0, "warning": 1, "info": 2}
	sort.SliceStable(out.Items, func(i, j int) bool {
		a, b := out.Items[i], out.Items[j]
		if rank[a.Level] != rank[b.Level] {
			return rank[a.Level] < rank[b.Level]
		}
		return a.At.After(b.At)
	})
	platform.JSON(w, 200, out)
}

// openAlerts lists the open warning and critical infrastructure alerts reach
// allows, each with its open incident, and the open incidents of usage
// alerts by key.
func (m *Module) openAlerts(ctx context.Context, reach platform.Reach, admin bool, visible map[string]ServerState) ([]Item, map[string]*IncidentRef, error) {
	rows, err := m.DB.Query(ctx, `SELECT a.id,a.key,a.type,a.level,COALESCE(a.environment_id::text,''),COALESCE(e.name,''),COALESCE(e.kind,''),a.resource_kind,a.resource_id,a.resource_name,a.title,a.message,a.started_at
FROM alerts a LEFT JOIN environments e ON e.id=a.environment_id
WHERE a.resolved_at IS NULL AND a.level IN ('warning','critical') AND (a.type=ANY($1) OR a.type=ANY($2))
ORDER BY a.started_at DESC LIMIT 500`, infrastructureAlerts, alertsmod.UsageTypes)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	items := []Item{}
	ids := []int64{}
	byID := map[int64]int{}
	usageIDs := map[int64]string{}
	for rows.Next() {
		var id int64
		var key, typ, kind string
		var it Item
		if err = rows.Scan(&id, &key, &typ, &it.Level, &it.EnvironmentID, &it.Environment, &kind, &it.ResourceKind, &it.ResourceID, &it.ResourceName, &it.Title, &it.Detail, &it.At); err != nil {
			return nil, nil, err
		}
		if it.EnvironmentID != "" {
			if _, ok := visible[it.EnvironmentID]; !ok {
				continue
			}
		}
		if (it.ResourceKind == "stack" || it.ResourceKind == "swarm") && it.ResourceID != "" && !reach(it.ResourceKind, it.ResourceID) {
			continue
		}
		// Proxmox, backup server and network path alerts are for
		// administrators only, as in GET /api/alerts.
		if !admin && alertsmod.AdminOnlyKinds[it.ResourceKind] {
			continue
		}
		ids = append(ids, id)
		if slices.Contains(alertsmod.UsageTypes, typ) {
			usageIDs[id] = key
			continue
		}
		it.ID, it.Source = fmt.Sprintf("alert:%d", id), "alert"
		switch typ {
		case "server_unreachable":
			it.Category, it.Page = "Server", "Servers"
		case "container_state":
			it.Category, it.Page = "Container", "Containers"
			if kind == "kubernetes" {
				it.Category, it.Page = "Kubernetes", "Kubernetes"
			}
		case "stack_state":
			it.Category, it.Page = "Stack", "Compose stacks"
		case "swarm_health":
			it.Category, it.Page = "Swarm", "Docker Swarm"
		case "proxmox_health", "proxmox_guest_stopped", "proxmox_disk_health", "proxmox_capacity":
			it.Category, it.Page = "Proxmox", "Proxmox"
		}
		byID[id] = len(items)
		items = append(items, it)
	}
	if err = rows.Err(); err != nil {
		return nil, nil, err
	}
	rows.Close()
	usage := map[string]*IncidentRef{}
	if len(ids) == 0 {
		return items, usage, nil
	}
	// Incidents are optional: without them the alerts still show.
	links, err := m.DB.Query(ctx, `SELECT DISTINCT ON (s.alert_id) s.alert_id,i.number,i.title,i.state FROM incident_signals s JOIN incidents i ON i.id=s.incident_id
WHERE s.alert_id=ANY($1) AND i.state<>'resolved' ORDER BY s.alert_id,i.number DESC`, ids)
	if err != nil {
		return items, usage, nil
	}
	defer links.Close()
	for links.Next() {
		var id int64
		var ref IncidentRef
		if links.Scan(&id, &ref.Number, &ref.Title, &ref.State) != nil {
			break
		}
		if i, ok := byID[id]; ok {
			items[i].Incident = &ref
		} else if key, ok := usageIDs[id]; ok {
			usage[key] = &ref
		}
	}
	return items, usage, nil
}

type waiting struct {
	env, name string
	count     int64
	since     time.Time
}
type waitingList []waiting

func (l waitingList) items() []Item {
	out := []Item{}
	for _, u := range l {
		noun := "updates"
		if u.count == 1 {
			noun = "update"
		}
		out = append(out, Item{ID: "image-updates:" + u.env, Source: "image-updates", Category: "Image update", Level: "info",
			Title: fmt.Sprintf("%d image %s waiting on %s", u.count, noun, u.name), Detail: "Newer images are available for running containers",
			EnvironmentID: u.env, Environment: u.name, ResourceKind: "environment", ResourceID: u.env, ResourceName: u.name, Page: "Image updates", At: u.since})
	}
	return out
}

// imageUpdates counts the available image updates on each visible server.
func (m *Module) imageUpdates(ctx context.Context, visible map[string]ServerState) (waitingList, error) {
	rows, err := m.DB.Query(ctx, `SELECT environment_id::text,count(*),COALESCE(min(available_since),max(checked_at)) FROM image_update_status WHERE state='available' GROUP BY 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := waitingList{}
	for rows.Next() {
		var u waiting
		if err = rows.Scan(&u.env, &u.count, &u.since); err != nil {
			return nil, err
		}
		if s, ok := visible[u.env]; ok {
			u.name = s.Name
			out = append(out, u)
		}
	}
	return out, rows.Err()
}

// failedDeployments are the stacks whose latest deployment in the last 24
// hours failed; deploying again successfully clears them.
func (m *Module) failedDeployments(ctx context.Context, reach platform.Reach, visible map[string]ServerState) ([]Item, error) {
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT ON (j.resource) j.id::text,j.state,j.label,j.finished_at,e.id::text,e.name,COALESCE(s.id::text,''),COALESCE(s.name,'')
FROM jobs j
JOIN environments e ON left(j.resource,length('compose:'||rtrim(e.endpoint,'/')||':'))='compose:'||rtrim(e.endpoint,'/')||':'
LEFT JOIN stacks s ON s.environment_id=e.id AND j.resource='compose:'||rtrim(e.endpoint,'/')||':'||s.name
WHERE j.kind='compose.deploy' AND j.state IN ('succeeded','failed') AND j.finished_at>now()-interval '24 hours'
ORDER BY j.resource,j.finished_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Item{}
	for rows.Next() {
		var job, state, label, env, envName, stack, stackName string
		var at time.Time
		if err = rows.Scan(&job, &state, &label, &at, &env, &envName, &stack, &stackName); err != nil {
			return nil, err
		}
		if _, ok := visible[env]; !ok || state != "failed" || (stack != "" && !reach("stack", stack)) {
			continue
		}
		name := stackName
		if name == "" {
			name, _, _ = strings.Cut(label, " · ")
		}
		it := Item{ID: "deployment:" + job, Source: "deployment", Category: "Deployment", Level: "warning",
			Title: "Deployment of " + name + " failed", Detail: "On " + envName + " · the latest deployment in the last 24 hours",
			EnvironmentID: env, Environment: envName, ResourceName: name, Page: "Executions", JobID: job, At: at}
		if stack != "" {
			it.ResourceKind, it.ResourceID = "stack", stack
		}
		out = append(out, it)
	}
	return out, rows.Err()
}
