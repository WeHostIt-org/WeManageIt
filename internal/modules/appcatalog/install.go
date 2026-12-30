package appcatalog

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/appmanifest"
	"wemanageit/internal/platform"
)

// Step is one thing set up for an app, and how it went.
type Step struct {
	// Key is secrets, deploy, health, domain, monitor, backup, tile, sso or
	// database.
	Key   string `json:"key"`
	Label string `json:"label"`
	// State is pending, done, failed, skipped or manual.
	State  string `json:"state"`
	Detail string `json:"detail"`
	// Ref is what was made, such as a monitor's ID.
	Ref string    `json:"ref"`
	At  time.Time `json:"at"`
}

var stepLabels = map[string]string{"secrets": "Secrets", "deploy": "Containers", "health": "Health", "domain": "Domain", "monitor": "Monitor", "backup": "Backup", "tile": "Start Page", "database": "Database", "sso": "Single Sign-On"}

// sealed is what an installation keeps sealed.
type sealed struct {
	Values    map[string]string `json:"values"`
	Generated []string          `json:"generated"`
	Rendered  string            `json:"rendered"`
	// SSO is the client an identity provider made for the app.
	SSO *Client `json:"sso,omitempty"`
}

// next is an update waiting for its execution.
type next struct {
	Manifest string `json:"manifest"`
	Sealed   sealed `json:"sealed"`
	URL      string `json:"url"`
	Target   string `json:"target"`
}

type install struct {
	id, source, app, env, server, name, state string
	manifest                                  *appmanifest.Manifest
	raw                                       string
	sealed                                    sealed
	next                                      *next
	options                                   Options
	url, message, job, jobState, by           string
	steps                                     []Step
	created, updated                          time.Time
}

func (i *install) secrets() []string {
	out := []string{}
	add := func(a *appmanifest.Manifest, s sealed) {
		for _, n := range a.Secrets() {
			if v := s.Values[n]; len(v) >= 4 {
				out = append(out, v)
			}
		}
		if s.SSO != nil {
			out = append(out, s.SSO.ClientSecret)
		}
	}
	add(i.manifest, i.sealed)
	if i.next != nil {
		if a, err := appmanifest.Parse([]byte(i.next.Manifest)); err == nil {
			add(a, i.next.Sealed)
		}
	}
	return out
}

func (i *install) step(key string) *Step {
	for n := range i.steps {
		if i.steps[n].Key == key {
			return &i.steps[n]
		}
	}
	i.steps = append(i.steps, Step{Key: key, Label: stepLabels[key], State: "pending", At: time.Now().UTC()})
	return &i.steps[len(i.steps)-1]
}

func (i *install) mark(key, state, detail, ref string) {
	s := i.step(key)
	s.State, s.Detail, s.Ref, s.At = state, detail, ref, time.Now().UTC()
}

func (i *install) target() string {
	if i.manifest.Web == nil {
		return ""
	}
	b, err := build(i.id, i.name, i.manifest, i.sealed.Values, i.options)
	if err != nil {
		return ""
	}
	return b.target
}

const installColumns = `SELECT i.id::text,i.source,i.app,i.environment_id::text,e.name,i.name,i.state,i.manifest,i.sealed,i.next,i.options,i.url,i.message,COALESCE(i.job_id::text,''),COALESCE(j.state,''),i.created_by_name,i.steps,i.created_at,i.updated_at
 FROM appcat_installs i JOIN environments e ON e.id=i.environment_id LEFT JOIN jobs j ON j.id=i.job_id `

func (m *Module) installs(ctx context.Context, where string, args ...any) ([]*install, error) {
	rows, err := m.DB.Query(ctx, installColumns+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*install{}
	for rows.Next() {
		i := &install{}
		var secret, pending string
		var options, steps []byte
		if err := rows.Scan(&i.id, &i.source, &i.app, &i.env, &i.server, &i.name, &i.state, &i.raw, &secret, &pending, &options, &i.url, &i.message, &i.job, &i.jobState, &i.by, &steps, &i.created, &i.updated); err != nil {
			return nil, err
		}
		if i.manifest, err = appmanifest.Parse([]byte(i.raw)); err != nil {
			return nil, fmt.Errorf("%s: %w", i.name, err)
		}
		open := func(s string, v any) error {
			t, err := m.Vault.Open(s)
			if err != nil {
				return errors.New("Could not decrypt the app's settings")
			}
			return json.Unmarshal([]byte(t), v)
		}
		if err := errors.Join(open(secret, &i.sealed), json.Unmarshal(options, &i.options), json.Unmarshal(steps, &i.steps)); err != nil {
			return nil, err
		}
		i.manifest = i.options.shared(i.manifest)
		if pending != "" {
			i.next = &next{}
			if err := open(pending, i.next); err != nil {
				return nil, err
			}
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

func (m *Module) load(ctx context.Context, id string) (*install, error) {
	if !uuidPattern.MatchString(id) {
		return nil, errors.New("App not found")
	}
	l, err := m.installs(ctx, `WHERE i.id=$1 AND i.state<>'removed'`, id)
	if err != nil {
		return nil, err
	}
	if len(l) == 0 {
		return nil, errors.New("App not found")
	}
	return l[0], nil
}

func (m *Module) seal(v any) string {
	b, _ := json.Marshal(v)
	return m.Vault.Seal(string(b))
}

// save writes an installation's progress. It is written even when the
// execution was cancelled, so what was made is never forgotten.
func (m *Module) save(ctx context.Context, i *install) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	steps, _ := json.Marshal(i.steps)
	pending := ""
	if i.next != nil {
		pending = m.seal(i.next)
	}
	_, err := m.DB.Exec(ctx, `UPDATE appcat_installs SET state=$2,manifest=$3,app_version=$4,revision=$5,sealed=$6,next=$7,url=$8,message=$9,steps=$10,updated_at=now() WHERE id=$1`,
		i.id, i.state, i.raw, i.manifest.Version, i.manifest.Revision, m.seal(i.sealed), pending, i.url, i.message, steps)
	return err
}

func (m *Module) install(w http.ResponseWriter, r *http.Request) {
	f, ok := m.app(w, r)
	if !ok {
		return
	}
	in, ok := m.decodeInstall(w, r)
	if !ok {
		return
	}
	ctx, u, id := r.Context(), platform.CurrentUser(r), platform.ID()
	b, v := m.plan(ctx, id, f, &in, nil)
	if !v.confirmed(w, in.Reviewed) {
		return
	}
	dangers := b.inspection.Dangers()
	if len(dangers) > 0 && m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	i := &install{id: id}
	if len(m.manifestSecrets(b)) > 0 {
		i.mark("secrets", "done", fmt.Sprintf("%d kept sealed, %d of them generated", len(m.manifestSecrets(b)), len(b.generated)), "")
	}
	if in.Options.Database.Install != "" {
		i.step("database")
	}
	i.step("deploy")
	i.step("health")
	if in.Options.Domain.Mode != "none" {
		i.step("domain")
	}
	if in.Options.Monitor.Enabled {
		i.step("monitor")
	}
	if in.Options.Backup.RepositoryID != "" {
		i.step("backup")
	}
	if in.Options.Tile {
		i.step("tile")
	}
	if in.Options.SSO.Provider != "" {
		i.step("sso")
	} else if s := f.manifest.SSO; s != nil {
		uris := redirects(f.manifest, b.url)
		i.mark("sso", "manual", "Register an application with your identity provider, with the redirect address "+strings.Join(uris, " and ")+". "+s.Note, "")
	}
	steps, _ := json.Marshal(i.steps)
	options, _ := json.Marshal(in.Options)
	if _, err := m.DB.Exec(ctx, `INSERT INTO appcat_installs(id,source,app,environment_id,name,state,manifest,app_version,revision,sealed,options,url,steps,created_by,created_by_name)
 VALUES($1,$2,$3,$4,$5,'installing',$6,$7,$8,$9,$10,$11,$12,$13,$14)`, id, f.source, f.manifest.ID, in.EnvironmentID, in.Name, f.raw, f.manifest.Version, f.manifest.Revision,
		m.seal(sealed{Values: b.values, Generated: b.generated, Rendered: b.rendered}), options, b.url, steps, u.ID, u.Username); err != nil {
		platform.Error(w, 409, "An app named "+in.Name+" is already on this server")
		return
	}
	if !m.start(w, r, "appcatalog.install", id, in.Name, "Install "+f.manifest.Name+" as "+in.Name, payload{InstallID: id, EnvironmentID: in.EnvironmentID}) {
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `DELETE FROM appcat_installs WHERE id=$1 AND state='installing'`, id)
		return
	}
	for _, d := range dangers {
		platform.Audit(m.DB, r, "appcatalog.risk.accept", id+" "+d.ID, "success")
	}
	platform.Audit(m.DB, r, "appcatalog.install", f.key()+"/"+id, "queued")
}

func (m *Module) manifestSecrets(b built) []string {
	return slices.DeleteFunc(b.manifest.Secrets(), func(n string) bool { return b.values[n] == "" })
}

// start queues an execution on an installation and answers with it.
func (m *Module) start(w http.ResponseWriter, r *http.Request, kind, id, name, label string, p payload) bool {
	j, err := m.Jobs.Enqueue(r.Context(), platform.CurrentUser(r), kind, "app:"+id, label, p)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return false
	}
	_, _ = m.DB.Exec(context.WithoutCancel(r.Context()), `UPDATE appcat_installs SET job_id=$2,updated_at=now() WHERE id=$1`, id, j.ID)
	w.Header().Set("Location", "/api/jobs/"+j.ID)
	platform.JSON(w, 202, map[string]string{"id": id, "name": name, "jobId": j.ID})
	return true
}

// compose runs a Compose action on an app's Stack inside this execution,
// holding the Stack so nothing else deploys it meanwhile.
func (m *Module) compose(ctx context.Context, x *run, action string) error {
	stack, err := m.Stacks.Lookup(ctx, x.i.env, x.i.name)
	if err != nil {
		return err
	}
	if stack == "" {
		return errors.New("The app's Stack is no longer in WeManageIt")
	}
	if m.Compose != nil {
		definition, _, err := m.Stacks.Saved(ctx, x.i.env, x.i.name)
		if err != nil {
			return err
		}
		return m.Compose(ctx, x.i.env, x.i.name, action, definition, x.out)
	}
	p, err := m.Stacks.PrepareProcedure(ctx, stack, action)
	if err != nil {
		return err
	}
	if err := m.Jobs.Lease(ctx, p.Resource); err != nil {
		return err
	}
	defer m.Jobs.Release(ctx, p.Resource)
	return m.Jobs.RunNow(ctx, p, x.out)
}

func (m *Module) up(ctx context.Context, x *run, definition string) error {
	if err := m.Stacks.SaveDefinition(ctx, x.i.env, x.i.name, definition, x.user); err != nil {
		return err
	}
	return m.compose(ctx, x, "deploy")
}

// healthy waits until every container of the app runs and none reports
// unhealthy.
func (m *Module) healthy(ctx context.Context, x *run) error {
	fmt.Fprintf(x.out, "Waiting for %s to be healthy.\n", x.i.name)
	deadline, last := time.Now().Add(m.HealthWait), ""
	for {
		h := m.health(ctx, x.i)
		if h.State == "healthy" {
			fmt.Fprintf(x.out, "%s\n", h.Detail)
			return nil
		}
		if h.Detail != last {
			last = h.Detail
			fmt.Fprintf(x.out, "%s\n", last)
		}
		if time.Now().After(deadline) {
			return errors.New(last)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(m.HealthPoll):
		}
	}
}

// Health is an app's containers in words.
type Health struct {
	// State is healthy, starting, unhealthy, stopped or unknown.
	State      string `json:"state"`
	Detail     string `json:"detail"`
	Running    int    `json:"running"`
	Containers int    `json:"containers"`
}

func (m *Module) health(ctx context.Context, i *install) Health {
	list, err := m.containers(ctx, i.env)
	if err != nil {
		return Health{State: "unknown", Detail: "The containers on " + i.server + " could not be read"}
	}
	return healthOf(list, i.name)
}

func healthOf(list []container, project string) Health {
	h := Health{}
	bad, starting := []string{}, []string{}
	for _, c := range list {
		if c.project() != project || strings.EqualFold(c.Labels["com.docker.compose.oneoff"], "true") {
			continue
		}
		h.Containers++
		if c.State == "running" {
			h.Running++
		}
		switch {
		case c.State != "running" || strings.Contains(c.Status, "(unhealthy)"):
			bad = append(bad, c.name())
		case strings.Contains(c.Status, "health: starting"):
			starting = append(starting, c.name())
		}
	}
	switch {
	case h.Containers == 0:
		h.State, h.Detail = "stopped", "No containers"
	case h.Running == 0:
		h.State, h.Detail = "stopped", "All containers are stopped"
	case len(bad) > 0:
		h.State, h.Detail = "unhealthy", strings.Join(bad, ", ")+" is not running well"
	case len(starting) > 0:
		h.State, h.Detail = "starting", strings.Join(starting, ", ")+" is starting"
	default:
		h.State, h.Detail = "healthy", fmt.Sprintf("%d of %d containers run", h.Running, h.Containers)
	}
	return h
}

func (m *Module) runInstall(ctx context.Context, x *run) error {
	i := x.i
	// The name was free when the install was asked for; it may not be now.
	if err := m.owns(ctx, i); err != nil {
		i.state, i.message = "failed", err.Error()
		i.mark("deploy", "failed", err.Error(), "")
		return errors.Join(err, m.save(ctx, i))
	}
	if err := m.provideDatabase(ctx, x); err != nil {
		i.state, i.message = "failed", "The app was not started, because its database could not be made: "+err.Error()
		return errors.Join(err, m.save(ctx, i))
	}
	// An app that is configured from its settings starts with its client in
	// them. For others the client is only shown, so they start without one.
	if err := m.signOn(ctx, x); err != nil && i.manifest.SSO != nil && i.manifest.SSO.Fills != nil {
		i.state, i.message = "failed", "The app was not started, because it could not be registered for single sign-on: "+err.Error()
		return errors.Join(err, m.save(ctx, i))
	}
	if err := m.up(ctx, x, i.sealed.Rendered); err != nil {
		// Nothing half-made stays behind: the containers go, the volumes
		// stay for a retry, and nothing has been wired yet.
		clean, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Minute)
		defer cancel()
		fmt.Fprintln(x.out, "The app did not start; taking down what was started.")
		if e := m.compose(clean, x, "down"); e != nil {
			fmt.Fprintln(x.out, "Could not take it down:", e)
		} else {
			_ = m.Stacks.Forget(clean, i.env, i.name, x.user)
		}
		i.state, i.message = "failed", "The app did not start: "+err.Error()
		i.mark("deploy", "failed", err.Error(), "")
		return errors.Join(err, m.save(ctx, i))
	}
	i.state, i.message = "active", ""
	i.mark("deploy", "done", fmt.Sprintf("%d services as the Stack %s", len(serviceNames(i)), i.name), "")
	if err := m.save(ctx, i); err != nil {
		return err
	}
	if err := m.healthy(ctx, x); err != nil {
		i.mark("health", "failed", err.Error(), "")
	} else {
		i.mark("health", "done", "Every container runs", "")
	}
	m.wire(ctx, x, []string{"domain", "monitor", "backup", "tile"})
	return m.save(ctx, i)
}

func serviceNames(i *install) []string {
	in, err := i.manifest.Preview()
	if err != nil {
		return nil
	}
	return in.Services
}

// wire makes the named steps that are part of this installation and not
// done. One that fails is reported, and the others go on.
func (m *Module) wire(ctx context.Context, x *run, keys []string) {
	for _, k := range keys {
		n := slices.IndexFunc(x.i.steps, func(s Step) bool { return s.Key == k })
		if n < 0 || x.i.steps[n].State == "done" {
			continue
		}
		detail, ref, err := m.make(ctx, x, k)
		if err != nil {
			fmt.Fprintf(x.out, "%s: %s\n", stepLabels[k], err)
			x.i.mark(k, "failed", err.Error(), "")
		} else {
			fmt.Fprintf(x.out, "%s: %s\n", stepLabels[k], detail)
			x.i.mark(k, "done", detail, ref)
		}
		// Saved after each, so an interrupted run knows what it made.
		_ = m.save(ctx, x.i)
	}
}

func (m *Module) make(ctx context.Context, x *run, key string) (detail, ref string, err error) {
	i, a := x.i, x.i.manifest
	switch key {
	case "tile":
		return "Shown on the Start page", "", nil
	case "domain":
		d := i.options.Domain
		if d.Mode == "labels" {
			return d.Host + ", through labels on the app", "", nil
		}
		if m.Route == nil {
			return "", "", errors.New("No proxy plugin can route a host name")
		}
		id, note, err := m.Route(ctx, d.Router, "app:"+i.id, d.Host, i.target())
		if err != nil {
			return "", "", err
		}
		return strings.TrimSpace(d.Host + " to " + i.target() + ". " + note), id, nil
	case "monitor":
		if a.Web == nil {
			return "", "", errors.New("The app has no web address to check")
		}
		var made struct{ ID string }
		err := m.call(ctx, x.user, "POST", "/api/uptime/monitors", map[string]any{"name": monitorName(a, i.name), "type": "http", "description": "Made by the app catalog",
			"spec": map[string]any{"url": i.url + a.Web.HealthPath}, "intervalSeconds": 60, "retryIntervalSeconds": 60, "maxRetries": 2, "active": true, "alerters": i.options.Monitor.Alerters}, &made)
		return "Checks " + i.url + a.Web.HealthPath, made.ID, err
	case "backup":
		type source map[string]any
		sources := []source{}
		for _, d := range a.Backup.Dumps {
			sources = append(sources, source{"name": d.Service, "kind": "container", "container": i.name + "-" + d.Service + "-1", "consistency": "exec", "preExec": d.Command, "postExec": d.Cleanup})
		}
		for _, v := range a.Backup.Volumes {
			sources = append(sources, source{"name": "volume-" + strings.ToLower(v), "kind": "volume", "volume": i.name + "_" + v})
		}
		b := i.options.Backup
		var made struct{ ID string }
		err := m.call(ctx, x.user, "POST", "/api/backup-policies", map[string]any{"name": policyName(i.name), "environmentId": i.env, "enabled": true, "sources": sources, "excludes": []string{}, "hooks": []any{},
			"retention": map[string]int{"daily": 7, "weekly": 4, "monthly": 6}, "env": map[string]string{}, "destinations": []map[string]string{{"repositoryId": b.RepositoryID}}, "schedule": b.Schedule, "timezone": b.Timezone}, &made)
		return "The policy " + policyName(i.name) + " runs at " + b.Schedule, made.ID, err
	}
	return "", "", errors.New("Unknown step")
}

// unmake removes what a step made. Something already gone is fine.
func (m *Module) unmake(ctx context.Context, x *run, key string) error {
	n := slices.IndexFunc(x.i.steps, func(s Step) bool { return s.Key == key })
	if n < 0 || x.i.steps[n].State != "done" {
		return nil
	}
	ref, d := x.i.steps[n].Ref, x.i.options.Domain
	var err error
	switch {
	case key == "domain" && d.Mode == "router" && m.Unroute != nil:
		err = m.Unroute(ctx, d.Router, "app:"+x.i.id, d.Host, ref)
	case key == "monitor" && ref != "":
		err = m.call(ctx, x.user, "DELETE", "/api/uptime/monitors/"+url.PathEscape(ref), nil, nil)
	case key == "backup" && ref != "":
		err = m.call(ctx, x.user, "DELETE", "/api/backup-policies/"+url.PathEscape(ref), nil, nil)
	}
	var gone *apiError
	if errors.As(err, &gone) && gone.status == 404 {
		err = nil
	}
	if err != nil {
		return fmt.Errorf("%s: %w", stepLabels[key], err)
	}
	x.i.mark(key, "skipped", "Removed", "")
	return nil
}

type apiError struct {
	status int
	msg    string
}

func (e *apiError) Error() string { return e.msg }

// call runs a request against Core's own API as the person who asked, so
// that module's rights, checks and audit trail apply.
func (m *Module) call(ctx context.Context, u platform.User, method, path string, body, out any) error {
	if m.API == nil {
		return errors.New("The API is not available")
	}
	var b []byte
	if body != nil {
		b, _ = json.Marshal(body)
	}
	req, err := http.NewRequestWithContext(platform.WithUser(ctx, u), method, "http://core"+path, bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	m.API.ServeHTTP(rec, req)
	if rec.Code >= 300 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &e)
		if e.Error == "" {
			e.Error = http.StatusText(rec.Code)
		}
		return &apiError{rec.Code, e.Error}
	}
	if out != nil {
		return json.Unmarshal(rec.Body.Bytes(), out)
	}
	return nil
}
